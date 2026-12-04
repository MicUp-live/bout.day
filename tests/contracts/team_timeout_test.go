package contracts

import (
	"errors"
	"slices"
	"testing"

	"jamline/internal/engine"
)

func refuses(t *testing.T, game *engine.Game, want error, command func() error) {
	t.Helper()
	before, undo := game.State(), game.UndoableTransitions()
	if err := command(); !errors.Is(err, want) || game.State() != before || !slices.Equal(game.UndoableTransitions(), undo) {
		t.Fatalf("the command should be refused with %v and no trace, got %v and %+v", want, err, game.State())
	}
}

// afterOneJam returns a game in the lineup after a ten-second jam that ended at 11s.
func afterOneJam(t *testing.T, rules engine.Ruleset) *engine.Game {
	t.Helper()
	game := newGame(t, rules)
	must(t, game.StartJam(1_000))
	must(t, game.EndJam(11_000))
	return game
}

// Mirrors CRG TeamImplTests.testTimeout and GameImplTests.testSetTimeoutType. JamLine delta: CRG's second call re-sets the running timeout (and Game.timeout can end a running jam or retype a running timeout); WFTDA 1.3 allows timeouts only between jams and JamLine refuses a new timeout while one runs. WFTDA 1.3.1 gives a team 60 seconds, shown as a countdown the officials end by hand.
func TestATeamCallsATimeoutBetweenJams(t *testing.T) {
	game := newGame(t, engine.StandardFlatTrackRules())
	refuses(t, game, engine.ErrInvalidTransition, func() error { return game.StartTeamTimeout(500, engine.Home) })
	must(t, game.StartJam(1_000))
	refuses(t, game, engine.ErrInvalidTransition, func() error { return game.StartTeamTimeout(5_000, engine.Home) })
	must(t, game.EndJam(11_000))
	refuses(t, game, engine.ErrUnknownTeam, func() error { return game.StartTeamTimeout(15_000, engine.TeamSide(9)) })
	refuses(t, game, engine.ErrStaleTransition, func() error { return game.StartTeamTimeout(10_000, engine.Home) })
	must(t, game.StartTeamTimeout(20_000, engine.Home))
	state := game.State()
	if state.Phase != engine.PhaseOfficialTimeout || state.TimeoutKind != engine.TimeoutTeam || state.TimeoutTeam != engine.Home ||
		state.Teams[0].TimeoutsLeft != 2 || state.Teams[1].TimeoutsLeft != 3 || state.PeriodClock.Running || state.LineupClock.Running ||
		!state.TimeoutClock.Running || !state.TimeoutClock.CountDown || state.TimeoutClock.MaxMs != 60_000 || state.TimeoutClock.ComputeDisplayMs(50_000) != 30_000 {
		t.Fatalf("unexpected team timeout: %+v", state)
	}
	refuses(t, game, engine.ErrInvalidTransition, func() error { return game.StartTeamTimeout(21_000, engine.Home) })
	refuses(t, game, engine.ErrInvalidTransition, func() error { return game.StartTeamTimeout(21_000, engine.Away) })
	refuses(t, game, engine.ErrInvalidTransition, func() error { return game.StartOfficialTimeout(21_000) })
	refuses(t, game, engine.ErrInvalidTransition, func() error { return game.StartOfficialReview(21_000, engine.Away) })
	refuses(t, game, engine.ErrInvalidTransition, func() error { return game.StartJam(21_000) })
	if running := game.State(); running.Phase != engine.PhaseOfficialTimeout || running.TimeoutClock.ComputeDisplayMs(500_000) != 0 {
		t.Fatalf("nothing should end the timeout but the officials, got %+v", running)
	}
	must(t, game.EndTimeout(100_000))
	waiting := game.State()
	if waiting.Phase != engine.PhaseAfterTimeout || waiting.TimeoutKind != engine.TimeoutNone || waiting.TimeoutTeam != 0 || waiting.TimeoutClock.Running ||
		waiting.Teams[0].TimeoutsLeft != 2 {
		t.Fatalf("ending the timeout should leave the count spent, got %+v", waiting)
	}
	must(t, game.StartJam(100_500))
	if state := game.State(); state.Phase != engine.PhaseJam || state.Jam != 2 || state.JamStartLate || !state.PeriodClock.Running {
		t.Fatalf("the next jam should start within the post-timeout window, got %+v", state)
	}
}

func TestATeamHasThreeTimeoutsForTheWholeGame(t *testing.T) {
	game := newGame(t, engine.StandardFlatTrackRules())
	start := int64(1_000)
	for i := range 3 {
		must(t, game.StartJam(start))
		must(t, game.EndJam(start+10_000))
		must(t, game.StartTeamTimeout(start+15_000, engine.Home))
		must(t, game.EndTimeout(start+16_000))
		if left := game.State().Teams[0].TimeoutsLeft; left != 2-i {
			t.Fatalf("timeout %d left %d", i+1, left)
		}
		start += 50_000
	}
	must(t, game.StartJam(start))
	must(t, game.EndJam(start+10_000))
	refuses(t, game, engine.ErrNoTimeoutsRemaining, func() error { return game.StartTeamTimeout(start+15_000, engine.Home) })
	must(t, game.StartTeamTimeout(start+15_000, engine.Away))
	if state := game.State(); state.Teams[1].TimeoutsLeft != 2 || state.Teams[0].TimeoutsLeft != 0 {
		t.Fatalf("each team has its own timeouts, got %+v", state.Teams)
	}
}

// WFTDA 1.3.1 gives three timeouts for the game. CRG Rule.java defaults Team.TimeoutsPer to game, so its default ruleset does not reset at halftime either; CRG's testTimeoutsResetAtHalf asserts the same two remaining after the second period starts.
func TestTeamTimeoutsDoNotResetAtHalftime(t *testing.T) {
	game := newGame(t, shortPeriodRules())
	must(t, game.StartJam(1_000))
	must(t, game.EndJam(11_000))
	must(t, game.StartTeamTimeout(15_000, engine.Home))
	must(t, game.EndTimeout(20_000))
	must(t, game.StartJam(41_000))
	must(t, game.EndJam(90_000))
	if state := game.State(); state.Phase != engine.PhaseBetweenPeriods {
		t.Fatalf("expected halftime, got %+v", state)
	}
	must(t, game.StartJam(130_000))
	must(t, game.EndJam(140_000))
	must(t, game.StartTeamTimeout(145_000, engine.Home))
	if left := game.State().Teams[0].TimeoutsLeft; left != 1 {
		t.Fatalf("the timeouts should carry across halftime, got %d", left)
	}
}

func TestTeamTimeoutsAndReviewsFollowTheRuleset(t *testing.T) {
	rules := engine.StandardFlatTrackRules()
	rules.TeamTimeouts = 1
	rules.OfficialReviewsPerPeriod = 2
	rules.TeamTimeoutDurationMs = 45_000
	game := afterOneJam(t, rules)
	if teams := game.State().Teams; teams[0].TimeoutsLeft != 1 || teams[1].ReviewsLeft != 2 {
		t.Fatalf("unexpected allowances: %+v", teams)
	}
	must(t, game.StartTeamTimeout(20_000, engine.Home))
	if clock := game.State().TimeoutClock; clock.MaxMs != 45_000 {
		t.Fatalf("unexpected timeout length: %+v", clock)
	}
	for _, bad := range []engine.Ruleset{{TeamTimeouts: -1}, {OfficialReviewsPerPeriod: -1}, {TeamTimeoutDurationMs: -1}} {
		rules := engine.StandardFlatTrackRules()
		rules.TeamTimeouts, rules.OfficialReviewsPerPeriod, rules.TeamTimeoutDurationMs = bad.TeamTimeouts, bad.OfficialReviewsPerPeriod, bad.TeamTimeoutDurationMs
		if _, err := engine.NewGame(rules); !errors.Is(err, engine.ErrInvalidRuleset) {
			t.Fatalf("a negative allowance should be invalid, got %v", err)
		}
	}
}

// Mirrors CRG TeamImplTests.testTimeoutCountOnUndo and testUnStart's undo of a stop; CRG recounts from its timeout list, JamLine restores the counts from the undo snapshot.
func TestUndoingATimeoutOrReviewGivesItBack(t *testing.T) {
	game := afterOneJam(t, engine.StandardFlatTrackRules())
	lineup := game.State()
	must(t, game.StartTeamTimeout(20_000, engine.Home))
	timeout := game.State()
	must(t, game.EndTimeout(30_000))
	must(t, game.ClockUndo(31_000))
	if state := game.State(); state != timeout || state.TimeoutKind != engine.TimeoutTeam || state.Teams[0].TimeoutsLeft != 2 {
		t.Fatalf("undoing the end should restore the running team timeout, got %+v", state)
	}
	must(t, game.ClockUndo(32_000))
	if state := game.State(); state != lineup || state.Teams[0].TimeoutsLeft != 3 {
		t.Fatalf("undoing the start should give the timeout back, got %+v", state)
	}
	must(t, game.StartOfficialReview(33_000, engine.Away))
	review := game.State()
	if review.Teams[1].ReviewsLeft != 0 || !review.Teams[1].ReviewRetainable {
		t.Fatalf("unexpected review: %+v", review)
	}
	must(t, game.SetOfficialReviewRetained(34_000, engine.Away, true))
	if got := game.UndoableTransitions()[0]; got != engine.TransitionRetainOfficialReview {
		t.Fatalf("undo label = %v", got)
	}
	must(t, game.ClockUndo(35_000))
	if state := game.State(); state != review {
		t.Fatalf("undoing the retain should restore the review in progress, got %+v", state)
	}
	must(t, game.ClockUndo(36_000))
	if state := game.State(); state != lineup || state.Teams[1].ReviewsLeft != 1 || state.Teams[1].ReviewRetainable {
		t.Fatalf("undoing the start should give the review back, got %+v", state)
	}
}

// Mirrors CRG TeamImplTests.testOfficialReview and testSetRetainedOfficialReview. JamLine delta: CRG lets the retain flag be cleared again and set on any later review; WFTDA 1.3.2 retains once per period, and a retain is a Head Referee finding, so only undo takes it back.
func TestATeamRetainsAnOfficialReviewOncePerPeriod(t *testing.T) {
	game := afterOneJam(t, engine.StandardFlatTrackRules())
	refuses(t, game, engine.ErrReviewNotRetainable, func() error { return game.SetOfficialReviewRetained(12_000, engine.Away, true) })
	must(t, game.StartOfficialReview(20_000, engine.Away))
	state := game.State()
	if state.TimeoutKind != engine.TimeoutOfficialReview || state.TimeoutTeam != engine.Away || state.Teams[1].ReviewsLeft != 0 ||
		state.TimeoutClock.CountDown || state.TimeoutClock.MaxMs != 0 || state.TimeoutClock.ComputeDisplayMs(900_000) != 880_000 {
		t.Fatalf("a review has no fixed length, got %+v", state)
	}
	must(t, game.SetOfficialReviewRetained(30_000, engine.Away, true))
	if teams := game.State().Teams[1]; teams.ReviewsLeft != 1 || !teams.ReviewRetained || teams.ReviewRetainable {
		t.Fatalf("a retained review should be restored, got %+v", teams)
	}
	refuses(t, game, engine.ErrReviewNotRetainable, func() error { return game.SetOfficialReviewRetained(31_000, engine.Away, true) })
	refuses(t, game, engine.ErrReviewNotRetainable, func() error { return game.SetOfficialReviewRetained(31_000, engine.Away, false) })
	must(t, game.EndTimeout(40_000))
	must(t, game.StartOfficialReview(41_000, engine.Away))
	must(t, game.EndTimeout(45_000))
	if teams := game.State().Teams[1]; teams.ReviewsLeft != 0 {
		t.Fatalf("the restored review should be spendable, got %+v", teams)
	}
	refuses(t, game, engine.ErrReviewNotRetainable, func() error { return game.SetOfficialReviewRetained(46_000, engine.Away, true) })
	refuses(t, game, engine.ErrNoReviewsRemaining, func() error { return game.StartOfficialReview(47_000, engine.Away) })
	must(t, game.SetOfficialReviewRetained(48_000, engine.Home, false))

	home := afterOneJam(t, engine.StandardFlatTrackRules())
	must(t, home.StartOfficialReview(20_000, engine.Home))
	must(t, home.EndTimeout(30_000))
	must(t, home.SetOfficialReviewRetained(31_000, engine.Home, true))
	if teams := home.State().Teams[0]; teams.ReviewsLeft != 1 {
		t.Fatalf("a review can be retained after it ends, got %+v", teams)
	}

	late := afterOneJam(t, engine.StandardFlatTrackRules())
	must(t, late.StartOfficialReview(20_000, engine.Home))
	must(t, late.EndTimeout(30_000))
	must(t, late.StartJam(50_000))
	refuses(t, late, engine.ErrReviewNotRetainable, func() error { return late.SetOfficialReviewRetained(51_000, engine.Home, true) })
}

func TestAReviewUsedAsATimeoutLastsSixtySecondsAndCannotBeRetained(t *testing.T) {
	game := afterOneJam(t, engine.StandardFlatTrackRules())
	must(t, game.UseOfficialReviewAsTimeout(20_000, engine.Home))
	state := game.State()
	if state.TimeoutKind != engine.TimeoutReviewAsTimeout || state.TimeoutTeam != engine.Home || state.Teams[0].ReviewsLeft != 0 ||
		state.Teams[0].TimeoutsLeft != 3 || state.Teams[0].ReviewRetainable || !state.TimeoutClock.CountDown || state.TimeoutClock.MaxMs != 60_000 ||
		state.TimeoutClock.ComputeDisplayMs(50_000) != 30_000 {
		t.Fatalf("unexpected review used as a timeout: %+v", state)
	}
	refuses(t, game, engine.ErrReviewNotRetainable, func() error { return game.SetOfficialReviewRetained(30_000, engine.Home, true) })
	must(t, game.EndTimeout(100_000))
	refuses(t, game, engine.ErrReviewNotRetainable, func() error { return game.SetOfficialReviewRetained(101_000, engine.Home, true) })
	refuses(t, game, engine.ErrNoReviewsRemaining, func() error { return game.UseOfficialReviewAsTimeout(102_000, engine.Home) })
}

func TestReviewsResetForEachPeriodAndNeverCarryForward(t *testing.T) {
	game := afterOneJam(t, shortPeriodRules())
	must(t, game.StartOfficialReview(15_000, engine.Home))
	must(t, game.SetOfficialReviewRetained(16_000, engine.Home, true))
	must(t, game.EndTimeout(20_000))
	must(t, game.StartOfficialReview(21_000, engine.Home))
	must(t, game.EndTimeout(25_000))
	must(t, game.StartJam(41_000))
	must(t, game.EndJam(90_000))
	if teams := game.State().Teams; teams[0].ReviewsLeft != 0 || !teams[0].ReviewRetained || teams[1].ReviewsLeft != 1 {
		t.Fatalf("the first period's reviews should stay with it until the next period starts, got %+v", teams)
	}
	must(t, game.StartJam(130_000))
	teams := game.State().Teams
	if teams[0].ReviewsLeft != 1 || teams[0].ReviewRetained || teams[0].ReviewRetainable || teams[1].ReviewsLeft != 1 || teams[1].ReviewRetained {
		t.Fatalf("each team should begin the second period with one review and no retain, got %+v", teams)
	}
	must(t, game.EndJam(140_000))
	must(t, game.StartOfficialReview(145_000, engine.Home))
	must(t, game.SetOfficialReviewRetained(146_000, engine.Home, true))
}

func TestTeamsCannotCallTimeoutsBeforeTheGameOrAfterAPeriodEnds(t *testing.T) {
	game := newGame(t, shortPeriodRules())
	refuses(t, game, engine.ErrInvalidTransition, func() error { return game.StartTeamTimeout(500, engine.Home) })
	refuses(t, game, engine.ErrInvalidTransition, func() error { return game.StartOfficialReview(500, engine.Home) })
	refuses(t, game, engine.ErrInvalidTransition, func() error { return game.UseOfficialReviewAsTimeout(500, engine.Home) })

	must(t, game.StartJam(1_000))
	must(t, game.EndJam(70_000))
	if state := game.State(); state.Phase != engine.PhaseBetweenPeriods {
		t.Fatalf("expected the first period to be over, got %+v", state)
	}
	refuses(t, game, engine.ErrInvalidTransition, func() error { return game.StartTeamTimeout(75_000, engine.Home) })
	refuses(t, game, engine.ErrInvalidTransition, func() error { return game.UseOfficialReviewAsTimeout(75_000, engine.Home) })

	final := newGame(t, shortPeriodRules())
	endRegulation(t, final)
	refuses(t, final, engine.ErrInvalidTransition, func() error { return final.StartTeamTimeout(175_000, engine.Home) })
}

// WFTDA 1.3.2: after the final jam of a period a review may be requested within 30 seconds of the jam's conclusion.
func TestATeamCanReviewWithin30SecondsOfThePeriodEnding(t *testing.T) {
	game := newGame(t, shortPeriodRules())
	must(t, game.StartJam(1_000))
	must(t, game.EndJam(70_000))
	must(t, game.StartOfficialReview(100_000, engine.Home))
	state := game.State()
	if state.Phase != engine.PhaseOfficialTimeout || state.Period != 1 || state.TimeoutKind != engine.TimeoutOfficialReview || !state.Teams[0].ReviewRetainable {
		t.Fatalf("unexpected review after the period: %+v", state)
	}
	must(t, game.SetOfficialReviewRetained(110_000, engine.Home, true))
	must(t, game.EndTimeout(120_000))
	closed := game.State()
	if closed.Phase != engine.PhaseBetweenPeriods || closed.Period != 1 || closed.PeriodClock.Running || closed.PeriodClock.BaseMs != 0 || closed.TimeoutKind != engine.TimeoutNone {
		t.Fatalf("ending the review should return to the closed period, got %+v", closed)
	}
	must(t, game.StartJam(150_000))
	if state := game.State(); state.Period != 2 || state.Jam != 1 || state.Teams[0].ReviewsLeft != 1 || state.Teams[0].ReviewRetained {
		t.Fatalf("the next jam should still open the next period, got %+v", state)
	}

	late := newGame(t, shortPeriodRules())
	must(t, late.StartJam(1_000))
	must(t, late.EndJam(70_000))
	refuses(t, late, engine.ErrInvalidTransition, func() error { return late.StartOfficialReview(100_001, engine.Home) })

	last := newGame(t, shortPeriodRules())
	ended := endRegulation(t, last)
	must(t, last.StartOfficialReview(ended+10_000, engine.Away))
	must(t, last.EndTimeout(ended+20_000))
	if state := last.State(); state.Phase != engine.PhaseRegulationEnded || state.Period != 2 {
		t.Fatalf("ending the review should return to the end of regulation, got %+v", state)
	}
	must(t, last.StartAdditionalJam(ended+21_000))
}

// WFTDA 1.3.3: after an official timeout with under 30 seconds left, teams may still call a timeout or review before the officials end the period.
func TestTeamsCanCallATimeoutAfterAnOfficialTimeoutAtTheEndOfAPeriod(t *testing.T) {
	newTimeoutGame := func() *engine.Game {
		game := newGame(t, lastPeriodRules(140_000))
		must(t, game.StartJam(1_000))
		must(t, game.EndJam(121_000))
		must(t, game.StartOfficialTimeout(122_000))
		must(t, game.EndTimeout(125_000))
		if state := game.State(); state.Phase != engine.PhaseAfterTimeout {
			t.Fatalf("expected the post-timeout wait, got %+v", state)
		}
		return game
	}

	startNextJam := func(t *testing.T, game *engine.Game, nowMs int64, remainingMs int64) {
		t.Helper()
		must(t, game.StartJam(nowMs))
		if state := game.State(); state.Phase != engine.PhaseJam || state.Jam != 2 || state.JamStartLate || !state.PeriodClock.Running ||
			state.PeriodClock.StartedAtServerMs != nowMs || state.PeriodClock.ComputeDisplayMs(nowMs) != remainingMs {
			t.Fatalf("the jam after the team timeout or review should restart the period clock, got %+v", state)
		}
	}

	game := newTimeoutGame()
	must(t, game.StartTeamTimeout(126_000, engine.Home))
	refuses(t, game, engine.ErrInvalidTransition, func() error { return game.EndPeriod(127_000) })
	must(t, game.EndTimeout(190_000))
	refuses(t, game, engine.ErrInvalidTransition, func() error { return game.EndPeriod(191_000) })
	startNextJam(t, game, 191_500, 19_000)

	review := newTimeoutGame()
	must(t, review.StartOfficialReview(126_000, engine.Away))
	must(t, review.EndTimeout(140_000))
	refuses(t, review, engine.ErrInvalidTransition, func() error { return review.EndPeriod(141_000) })
	startNextJam(t, review, 151_000, 19_000)

	asTimeout := newTimeoutGame()
	must(t, asTimeout.UseOfficialReviewAsTimeout(126_000, engine.Home))
	must(t, asTimeout.EndTimeout(190_000))
	refuses(t, asTimeout, engine.ErrInvalidTransition, func() error { return asTimeout.EndPeriod(191_000) })
	startNextJam(t, asTimeout, 191_500, 19_000)

	laterOfficial := newTimeoutGame()
	must(t, laterOfficial.StartTeamTimeout(126_000, engine.Home))
	must(t, laterOfficial.EndTimeout(130_000))
	must(t, laterOfficial.StartOfficialTimeout(131_000))
	must(t, laterOfficial.EndTimeout(132_000))
	refuses(t, laterOfficial, engine.ErrInvalidTransition, func() error { return laterOfficial.EndPeriod(133_000) })

	undone := newTimeoutGame()
	must(t, undone.StartTeamTimeout(126_000, engine.Home))
	must(t, undone.ClockUndo(127_000))
	must(t, undone.EndPeriod(128_000))
	if state := undone.State(); state.Phase != engine.PhaseRegulationEnded || state.Teams[0].TimeoutsLeft != 3 {
		t.Fatalf("undoing the team timeout should restore the officials' ability to end the period, got %+v", state)
	}

	declined := newTimeoutGame()
	must(t, declined.EndPeriod(126_000))
	if state := declined.State(); state.Phase != engine.PhaseRegulationEnded || state.Teams[0].TimeoutsLeft != 3 {
		t.Fatalf("declining should end the period untouched, got %+v", state)
	}

	fromLineup := func(start func(*engine.Game, int64) error) {
		t.Helper()
		game := newGame(t, lastPeriodRules(140_000))
		must(t, game.StartJam(1_000))
		must(t, game.EndJam(121_000))
		if state := game.State(); state.Phase != engine.PhaseLineup || state.PeriodClock.ComputeDisplayMs(121_000) != 20_000 {
			t.Fatalf("expected a short leftover lineup, got %+v", state)
		}
		must(t, start(game, 122_000))
		must(t, game.EndTimeout(130_000))
		refuses(t, game, engine.ErrInvalidTransition, func() error { return game.EndPeriod(131_000) })
		startNextJam(t, game, 151_000, 19_000)
	}
	fromLineup(func(game *engine.Game, now int64) error { return game.StartTeamTimeout(now, engine.Home) })
	fromLineup(func(game *engine.Game, now int64) error { return game.StartOfficialReview(now, engine.Away) })
}

func TestTeamTimeoutsAndReviewsDuringTheOvertimeLineupKeepOvertimeOpen(t *testing.T) {
	game := newGame(t, shortPeriodRules())
	ended := endRegulation(t, game)
	must(t, game.StartOvertime(ended))
	must(t, game.StartTeamTimeout(ended+10_000, engine.Home))
	state := game.State()
	if state.Phase != engine.PhaseOfficialTimeout || !state.InOvertime || state.Period != 2 || state.PeriodClock.Running || state.PeriodClock.BaseMs != 0 ||
		state.LineupClock.Running || state.Teams[0].TimeoutsLeft != 2 {
		t.Fatalf("unexpected overtime timeout: %+v", state)
	}
	must(t, game.EndTimeout(ended+20_000))
	must(t, game.StartOfficialReview(ended+21_000, engine.Away))
	must(t, game.SetOfficialReviewRetained(ended+22_000, engine.Away, true))
	must(t, game.EndTimeout(ended+30_000))
	waiting := game.State()
	if waiting.Phase != engine.PhaseAfterTimeout || !waiting.InOvertime || waiting.Period != 2 || waiting.PeriodClock.Running || waiting.PeriodClock.BaseMs != 0 ||
		waiting.Teams[1].ReviewsLeft != 1 {
		t.Fatalf("the overtime should stay open after the timeouts, got %+v", waiting)
	}
	must(t, game.StartJam(ended+31_000))
	if jam := game.State(); jam.Phase != engine.PhaseJam || !jam.InOvertime || jam.PeriodClock.Running || jam.JamStartLate {
		t.Fatalf("the next jam should be overtime, got %+v", jam)
	}
}
