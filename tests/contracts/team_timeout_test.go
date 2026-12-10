package contracts

import (
	"errors"
	"testing"

	"jamline/internal/engine"
)

func TestATeamCallsATimeoutBetweenJams(t *testing.T) {
	bout := newBout(t, engine.StandardFlatTrackRules())
	bout.StartJam(1_000)
	bout.RefusesWithoutTrace(engine.ErrInvalidTransition, "a team timeout waits for the jam to end", func() { bout.StartTeamTimeout(5_000, engine.Home) })
	bout.EndJam(11_000)
	bout.RefusesWithoutTrace(engine.ErrUnknownTeam, "only home or away can call a timeout", func() { bout.StartTeamTimeout(15_000, engine.TeamSide(9)) })
	bout.RefusesWithoutTrace(engine.ErrStaleTransition, "a timeout stamped before the jam end is stale", func() { bout.StartTeamTimeout(10_000, engine.Home) })
	bout.StartTeamTimeout(20_000, engine.Home)
	state := bout.State()
	if state.Phase != engine.PhaseOfficialTimeout || state.TimeoutKind != engine.TimeoutTeam || state.TimeoutTeam != engine.Home ||
		state.Teams[0].TimeoutsLeft != 2 || state.Teams[1].TimeoutsLeft != 3 || state.PeriodClock.Running || state.LineupClock.Running ||
		!state.TimeoutClock.Running || !state.TimeoutClock.CountDown || state.TimeoutClock.MaxMs != 60_000 || state.TimeoutClock.ComputeDisplayMs(50_000) != 30_000 {
		t.Fatalf("unexpected team timeout: %+v", state)
	}
	if running := bout.State(); running.Phase != engine.PhaseOfficialTimeout || running.TimeoutClock.ComputeDisplayMs(500_000) != 0 {
		t.Fatalf("nothing should end the timeout but the officials, got %+v", running)
	}
	bout.EndTimeout(100_000)
	waiting := bout.State()
	if waiting.Phase != engine.PhaseAfterTimeout || waiting.TimeoutKind != engine.TimeoutNone || waiting.TimeoutTeam != 0 || waiting.TimeoutClock.Running ||
		waiting.Teams[0].TimeoutsLeft != 2 {
		t.Fatalf("ending the timeout should leave the count spent, got %+v", waiting)
	}
	bout.StartJam(100_500)
	if state := bout.State(); state.Phase != engine.PhaseJam || state.Jam != 2 || state.JamStartLate || !state.PeriodClock.Running {
		t.Fatalf("the next jam should start within the post-timeout window, got %+v", state)
	}
}

func TestATeamHasThreeTimeoutsForTheWholeGame(t *testing.T) {
	bout := newBout(t, engine.StandardFlatTrackRules())
	start := int64(1_000)
	for i := range 3 {
		bout.StartJam(start)
		bout.EndJam(start + 10_000)
		bout.StartTeamTimeout(start+15_000, engine.Home)
		bout.EndTimeout(start + 16_000)
		if left := bout.State().Teams[0].TimeoutsLeft; left != 2-i {
			t.Fatalf("timeout %d left %d", i+1, left)
		}
		start += 50_000
	}
	bout.StartJam(start)
	bout.EndJam(start + 10_000)
	// Officials may grant an extra timeout without locking out the SBO; count floors at 0.
	bout.StartTeamTimeout(start+15_000, engine.Home)
	bout.EndTimeout(start + 16_000)
	bout.StartTeamTimeout(start+17_000, engine.Away)
	if state := bout.State(); state.Teams[1].TimeoutsLeft != 2 || state.Teams[0].TimeoutsLeft != 0 {
		t.Fatalf("each team has its own timeouts, got %+v", state.Teams)
	}
}

// WFTDA 1.3.1 gives three timeouts for the game. CRG Rule.java defaults Team.TimeoutsPer to game, so its default ruleset does not reset at halftime either; CRG's testTimeoutsResetAtHalf asserts the same two remaining after the second period starts.
func TestTeamTimeoutsDoNotResetAtHalftime(t *testing.T) {
	bout := newBout(t, shortPeriodRules())
	bout.StartJam(1_000)
	bout.EndJam(11_000)
	bout.StartTeamTimeout(15_000, engine.Home)
	bout.EndTimeout(20_000)
	bout.StartJam(41_000)
	bout.EndJam(90_000)
	if state := bout.State(); state.Phase != engine.PhaseBetweenPeriods {
		t.Fatalf("expected halftime, got %+v", state)
	}
	bout.StartJam(130_000)
	bout.EndJam(140_000)
	bout.StartTeamTimeout(145_000, engine.Home)
	if left := bout.State().Teams[0].TimeoutsLeft; left != 1 {
		t.Fatalf("the timeouts should carry across halftime, got %d", left)
	}
}

func TestTeamTimeoutsAndReviewsFollowTheRuleset(t *testing.T) {
	rules := engine.StandardFlatTrackRules()
	rules.TeamTimeouts = 1
	rules.OfficialReviewsPerPeriod = 2
	rules.TeamTimeoutDurationMs = 45_000
	bout := boutAfterOneJam(t, rules)
	if teams := bout.State().Teams; teams[0].TimeoutsLeft != 1 || teams[1].ReviewsLeft != 2 {
		t.Fatalf("unexpected allowances: %+v", teams)
	}
	bout.StartTeamTimeout(20_000, engine.Home)
	if clock := bout.State().TimeoutClock; clock.MaxMs != 45_000 {
		t.Fatalf("unexpected timeout length: %+v", clock)
	}
	for _, mutate := range []func(*engine.Ruleset){
		func(r *engine.Ruleset) { r.TeamTimeouts = -1 },
		func(r *engine.Ruleset) { r.OfficialReviewsPerPeriod = -1 },
		func(r *engine.Ruleset) { r.TeamTimeoutDurationMs = -1 },
	} {
		rules := engine.StandardFlatTrackRules()
		mutate(&rules)
		if _, err := engine.NewGame(rules); !errors.Is(err, engine.ErrInvalidRuleset) {
			t.Fatalf("a negative allowance should be invalid, got %v", err)
		}
	}
}

// Mirrors CRG TeamImplTests.testTimeoutCountOnUndo and testUnStart's undo of a stop; CRG recounts from its timeout list, JamLine restores the counts from the undo snapshot.
func TestUndoingATimeoutOrReviewGivesItBack(t *testing.T) {
	bout := boutAfterOneJam(t, engine.StandardFlatTrackRules())
	lineup := bout.State()
	bout.StartTeamTimeout(20_000, engine.Home)
	timeout := bout.State()
	bout.EndTimeout(30_000)
	bout.ClockUndo(31_000)
	if state := bout.State(); state != timeout || state.TimeoutKind != engine.TimeoutTeam || state.Teams[0].TimeoutsLeft != 2 {
		t.Fatalf("undoing the end should restore the running team timeout, got %+v", state)
	}
	bout.ClockUndo(32_000)
	if state := bout.State(); state != lineup || state.Teams[0].TimeoutsLeft != 3 {
		t.Fatalf("undoing the start should give the timeout back, got %+v", state)
	}
	bout.StartOfficialReview(33_000, engine.Away)
	review := bout.State()
	if review.Teams[1].ReviewsLeft != 0 || !review.Teams[1].ReviewRetainable {
		t.Fatalf("unexpected review: %+v", review)
	}
	bout.SetOfficialReviewRetained(34_000, engine.Away, true)
	if got := bout.UndoableTransitions()[0]; got != engine.TransitionRetainOfficialReview {
		t.Fatalf("undo label = %v", got)
	}
	bout.ClockUndo(35_000)
	if state := bout.State(); state != review {
		t.Fatalf("undoing the retain should restore the review in progress, got %+v", state)
	}
	bout.ClockUndo(36_000)
	if state := bout.State(); state != lineup || state.Teams[1].ReviewsLeft != 1 || state.Teams[1].ReviewRetainable {
		t.Fatalf("undoing the start should give the review back, got %+v", state)
	}
}

// Mirrors CRG TeamImplTests.testOfficialReview and testSetRetainedOfficialReview.
func TestATeamRetainsAnOfficialReview(t *testing.T) {
	bout := boutAfterOneJam(t, engine.StandardFlatTrackRules())
	bout.StartOfficialReview(20_000, engine.Away)
	state := bout.State()
	if state.TimeoutKind != engine.TimeoutOfficialReview || state.TimeoutTeam != engine.Away || state.Teams[1].ReviewsLeft != 0 ||
		state.TimeoutClock.CountDown || state.TimeoutClock.MaxMs != 0 || state.TimeoutClock.ComputeDisplayMs(900_000) != 880_000 {
		t.Fatalf("a review has no fixed length, got %+v", state)
	}
	bout.SetOfficialReviewRetained(30_000, engine.Away, true)
	if teams := bout.State().Teams[1]; teams.ReviewsLeft != 1 || !teams.ReviewRetained || teams.ReviewRetainable {
		t.Fatalf("a retained review should be restored, got %+v", teams)
	}
	bout.SetOfficialReviewRetained(31_000, engine.Away, false)
	if teams := bout.State().Teams[1]; teams.ReviewsLeft != 0 || teams.ReviewRetained {
		t.Fatalf("clearing retained flag should restore count, got %+v", teams)
	}
	bout.SetOfficialReviewRetained(32_000, engine.Away, true)
	bout.EndTimeout(40_000)
	bout.StartOfficialReview(41_000, engine.Away)
	bout.EndTimeout(45_000)
	if teams := bout.State().Teams[1]; teams.ReviewsLeft != 0 {
		t.Fatalf("the restored review should be spendable, got %+v", teams)
	}
	bout.SetOfficialReviewRetained(48_000, engine.Home, false)

	home := boutAfterOneJam(t, engine.StandardFlatTrackRules())
	home.StartOfficialReview(20_000, engine.Home)
	home.EndTimeout(30_000)
	home.SetOfficialReviewRetained(31_000, engine.Home, true)
	if teams := home.State().Teams[0]; teams.ReviewsLeft != 1 {
		t.Fatalf("a review can be retained after it ends, got %+v", teams)
	}
}

func TestAReviewUsedAsATimeoutLastsSixtySeconds(t *testing.T) {
	bout := boutAfterOneJam(t, engine.StandardFlatTrackRules())
	bout.UseOfficialReviewAsTimeout(20_000, engine.Home)
	state := bout.State()
	if state.TimeoutKind != engine.TimeoutReviewAsTimeout || state.TimeoutTeam != engine.Home || state.Teams[0].ReviewsLeft != 0 ||
		state.Teams[0].TimeoutsLeft != 3 || state.Teams[0].ReviewRetainable || !state.TimeoutClock.CountDown || state.TimeoutClock.MaxMs != 60_000 ||
		state.TimeoutClock.ComputeDisplayMs(50_000) != 30_000 {
		t.Fatalf("unexpected review used as a timeout: %+v", state)
	}
	bout.EndTimeout(100_000)
}

func TestReviewsResetForEachPeriodAndNeverCarryForward(t *testing.T) {
	bout := boutAfterOneJam(t, shortPeriodRules())
	bout.StartOfficialReview(15_000, engine.Home)
	bout.SetOfficialReviewRetained(16_000, engine.Home, true)
	bout.EndTimeout(20_000)
	bout.StartOfficialReview(21_000, engine.Home)
	bout.EndTimeout(25_000)
	bout.StartJam(41_000)
	bout.EndJam(90_000)
	if teams := bout.State().Teams; teams[0].ReviewsLeft != 0 || !teams[0].ReviewRetained || teams[1].ReviewsLeft != 1 {
		t.Fatalf("the first period's reviews should stay with it until the next period starts, got %+v", teams)
	}
	bout.StartJam(130_000)
	teams := bout.State().Teams
	if teams[0].ReviewsLeft != 1 || teams[0].ReviewRetained || teams[0].ReviewRetainable || teams[1].ReviewsLeft != 1 || teams[1].ReviewRetained {
		t.Fatalf("each team should begin the second period with one review and no retain, got %+v", teams)
	}
	bout.EndJam(140_000)
	bout.StartOfficialReview(145_000, engine.Home)
	bout.SetOfficialReviewRetained(146_000, engine.Home, true)
}

func TestATeamCanReviewAfterThePeriodEnds(t *testing.T) {
	bout := newBout(t, shortPeriodRules())
	bout.StartJam(1_000)
	bout.EndJam(70_000)
	bout.StartOfficialReview(100_000, engine.Home)
	state := bout.State()
	if state.Phase != engine.PhaseOfficialTimeout || state.Period != 1 || state.TimeoutKind != engine.TimeoutOfficialReview || !state.Teams[0].ReviewRetainable {
		t.Fatalf("unexpected review after the period: %+v", state)
	}
	bout.SetOfficialReviewRetained(110_000, engine.Home, true)
	bout.EndTimeout(120_000)
	closed := bout.State()
	if closed.Phase != engine.PhaseBetweenPeriods || closed.Period != 1 || closed.PeriodClock.Running || closed.PeriodClock.BaseMs != 0 || closed.TimeoutKind != engine.TimeoutNone {
		t.Fatalf("ending the review should return to the closed period, got %+v", closed)
	}
	bout.StartJam(150_000)
	if state := bout.State(); state.Period != 2 || state.Jam != 1 || state.Teams[0].ReviewsLeft != 1 || state.Teams[0].ReviewRetained {
		t.Fatalf("the next jam should still open the next period, got %+v", state)
	}

	last := newBout(t, shortPeriodRules())
	ended := last.EndRegulation()
	last.StartOfficialReview(ended+10_000, engine.Away)
	last.EndTimeout(ended + 20_000)
	if state := last.State(); state.Phase != engine.PhaseRegulationEnded || state.Period != 2 {
		t.Fatalf("ending the review should return to the end of regulation, got %+v", state)
	}
	last.StartAdditionalJam(ended + 21_000)
}

func TestTeamsCanCallATimeoutAfterAnOfficialTimeoutAtTheEndOfAPeriod(t *testing.T) {
	newTimeoutGame := func() *bout {
		bout := newBout(t, lastPeriodRules(140_000))
		bout.StartJam(1_000)
		bout.EndJam(121_000)
		bout.StartOfficialTimeout(122_000)
		bout.EndTimeout(125_000)
		if state := bout.State(); state.Phase != engine.PhaseAfterTimeout {
			t.Fatalf("expected the post-timeout wait, got %+v", state)
		}
		return bout
	}

	startNextJam := func(t *testing.T, b *bout, nowMs, remainingMs int64) {
		t.Helper()
		b.StartJam(nowMs)
		if state := b.State(); state.Phase != engine.PhaseJam || state.Jam != 2 || state.JamStartLate || !state.PeriodClock.Running ||
			state.PeriodClock.StartedAtServerMs != nowMs || state.PeriodClock.ComputeDisplayMs(nowMs) != remainingMs {
			t.Fatalf("the jam after the team timeout or review should restart the period clock, got %+v", state)
		}
	}

	teamTimeout := newTimeoutGame()
	teamTimeout.StartTeamTimeout(126_000, engine.Home)
	teamTimeout.EndTimeout(190_000)
	startNextJam(t, teamTimeout, 191_500, 19_000)

	review := newTimeoutGame()
	review.StartOfficialReview(126_000, engine.Away)
	review.EndTimeout(140_000)
	startNextJam(t, review, 151_000, 19_000)

	asTimeout := newTimeoutGame()
	asTimeout.UseOfficialReviewAsTimeout(126_000, engine.Home)
	asTimeout.EndTimeout(190_000)
	startNextJam(t, asTimeout, 191_500, 19_000)

	undone := newTimeoutGame()
	undone.StartTeamTimeout(126_000, engine.Home)
	undone.ClockUndo(127_000)
	undone.EndPeriod(128_000)
	if state := undone.State(); state.Phase != engine.PhaseRegulationEnded || state.Teams[0].TimeoutsLeft != 3 {
		t.Fatalf("undoing the team timeout should restore the officials' ability to end the period, got %+v", state)
	}

	declined := newTimeoutGame()
	declined.EndPeriod(126_000)
	if state := declined.State(); state.Phase != engine.PhaseRegulationEnded || state.Teams[0].TimeoutsLeft != 3 {
		t.Fatalf("declining should end the period untouched, got %+v", state)
	}

	fromLineup := func(start func(*bout, int64)) {
		t.Helper()
		bout := newBout(t, lastPeriodRules(140_000))
		bout.StartJam(1_000)
		bout.EndJam(121_000)
		if state := bout.State(); state.Phase != engine.PhaseLineup || state.PeriodClock.ComputeDisplayMs(121_000) != 20_000 {
			t.Fatalf("expected a short leftover lineup, got %+v", state)
		}
		start(bout, 122_000)
		bout.EndTimeout(130_000)
		startNextJam(t, bout, 151_000, 19_000)
	}
	fromLineup(func(b *bout, now int64) { b.StartTeamTimeout(now, engine.Home) })
	fromLineup(func(b *bout, now int64) { b.StartOfficialReview(now, engine.Away) })
}

func TestTeamTimeoutsAndReviewsDuringTheOvertimeLineupKeepOvertimeOpen(t *testing.T) {
	bout := newBout(t, shortPeriodRules())
	ended := bout.EndRegulation()
	bout.StartOvertime(ended)
	bout.StartTeamTimeout(ended+10_000, engine.Home)
	state := bout.State()
	if state.Phase != engine.PhaseOfficialTimeout || !state.InOvertime || state.Period != 2 || state.PeriodClock.Running || state.PeriodClock.BaseMs != 0 ||
		state.LineupClock.Running || state.Teams[0].TimeoutsLeft != 2 {
		t.Fatalf("unexpected overtime timeout: %+v", state)
	}
	bout.EndTimeout(ended + 20_000)
	bout.StartOfficialReview(ended+21_000, engine.Away)
	bout.SetOfficialReviewRetained(ended+22_000, engine.Away, true)
	bout.EndTimeout(ended + 30_000)
	waiting := bout.State()
	if waiting.Phase != engine.PhaseAfterTimeout || !waiting.InOvertime || waiting.Period != 2 || waiting.PeriodClock.Running || waiting.PeriodClock.BaseMs != 0 ||
		waiting.Teams[1].ReviewsLeft != 1 {
		t.Fatalf("the overtime should stay open after the timeouts, got %+v", waiting)
	}
	bout.StartJam(ended + 60_000)
	if jam := bout.State(); jam.Phase != engine.PhaseJam || !jam.InOvertime || jam.PeriodClock.Running || jam.JamStartLate {
		t.Fatalf("the next jam should be overtime, got %+v", jam)
	}
}
