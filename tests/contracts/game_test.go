package contracts

import (
	"errors"
	"slices"
	"testing"

	"jamline/internal/engine"
)

// Ported from CRG ScoreBoard GameImplTests.testStartJam_startOfPeriod and testStartJam_duringPeriod. JamLine delta: CRG starts a jam whenever the SBO asks; WFTDA 1.1 requires at least 30 seconds between jams, so JamLine refuses an earlier start.
func TestScoreboardOperatorStartsNextJamAfterConfiguredLineup(t *testing.T) {
	rules := engine.StandardFlatTrackRules()
	rules.LineupDurationMs = 20_000
	game := newGame(t, rules)
	if state := game.State(); state.Phase != engine.PhaseScheduled || state.Period != 0 || state.Jam != 0 || state.PeriodClock.Running {
		t.Fatalf("unexpected scheduled state: %+v", state)
	}
	if err := game.StartJam(1_000); err != nil {
		t.Fatal(err)
	}
	firstJam := game.State()
	if firstJam.Phase != engine.PhaseJam || firstJam.Period != 1 || firstJam.Jam != 1 ||
		!firstJam.PeriodClock.Running || !firstJam.JamClock.Running ||
		firstJam.PeriodClock.ComputeDisplayMs(1_000) != 1_800_000 || firstJam.JamClock.ComputeDisplayMs(1_000) != 120_000 {
		t.Fatalf("unexpected first jam state: %+v", firstJam)
	}
	if err := game.EndJam(51_000); err != nil {
		t.Fatal(err)
	}
	lineup := game.State()
	if lineup.Phase != engine.PhaseLineup || lineup.JamClock.Running || lineup.JamClock.BaseMs != 70_000 ||
		lineup.PeriodClock != firstJam.PeriodClock || !lineup.LineupClock.Running || lineup.LineupClock.ComputeDisplayMs(71_000) != 20_000 {
		t.Fatalf("unexpected lineup state: %+v", lineup)
	}
	if err := game.StartJam(70_999); !errors.Is(err, engine.ErrLineupInProgress) || game.State() != lineup {
		t.Fatalf("normal start should wait for the configured lineup, got %v and %+v", err, game.State())
	}
	if err := game.StartJam(71_000); err != nil {
		t.Fatal(err)
	}
	secondJam := game.State()
	if secondJam.Phase != engine.PhaseJam || secondJam.Jam != 2 || secondJam.Period != 1 || secondJam.JamStartLate ||
		secondJam.PeriodClock != firstJam.PeriodClock || !secondJam.JamClock.Running || secondJam.JamClock.BaseMs != 120_000 || secondJam.LineupClock.Running {
		t.Fatalf("unexpected second jam state: %+v", secondJam)
	}
}

func TestScoreboardOperatorCanRecordALateJamStart(t *testing.T) {
	game := newGame(t, engine.StandardFlatTrackRules())
	if err := game.StartJam(1_000); err != nil {
		t.Fatal(err)
	}
	if err := game.EndJam(51_000); err != nil {
		t.Fatal(err)
	}
	if err := game.StartJam(85_000); err != nil {
		t.Fatal(err)
	}
	if state := game.State(); state.Phase != engine.PhaseJam || !state.JamStartLate || state.JamClock.StartedAtServerMs != 85_000 {
		t.Fatalf("the late jam should start with a warning, got %+v", state)
	}
	if err := game.EndJam(90_000); err != nil {
		t.Fatal(err)
	}
	if err := game.StartJam(120_000); err != nil {
		t.Fatal(err)
	}
	if game.State().JamStartLate {
		t.Fatal("an on-time jam should clear the previous late-start warning")
	}
}

// Ported from CRG ScoreBoard GameImplTests.testPeriodClockEnd_duringJam, testStopJam_endOfPeriod (here in period 1), and testStartJam_lateInIntermission. JamLine has no intermission clock, so the next start opens the next period once the WFTDA 1.1 minimum gap has passed.
func TestScoreboardOperatorFinishesJamAfterPeriodClockExpires(t *testing.T) {
	rules := engine.StandardFlatTrackRules()
	rules.PeriodDurationMs = 60_000
	game := newGame(t, rules)
	if err := game.StartJam(1_000); err != nil {
		t.Fatal(err)
	}
	before := game.State()
	if err := game.EndPeriod(61_000); !errors.Is(err, engine.ErrInvalidTransition) || game.State() != before {
		t.Fatalf("a period cannot end during an active jam, got %v and %+v", err, game.State())
	}
	if before.PeriodClock.ComputeDisplayMs(81_000) != 0 || before.JamClock.ComputeDisplayMs(81_000) != 40_000 {
		t.Fatalf("jam should retain time after the period clock reaches zero, got %+v", before)
	}
	if err := game.EndJam(81_000); err != nil {
		t.Fatal(err)
	}
	betweenPeriods := game.State()
	if betweenPeriods.Phase != engine.PhaseBetweenPeriods || betweenPeriods.PeriodClock.Running || betweenPeriods.LineupClock.Running {
		t.Fatalf("unexpected end-of-period state: %+v", betweenPeriods)
	}
	if err := game.StartJam(110_999); !errors.Is(err, engine.ErrLineupInProgress) || game.State() != betweenPeriods {
		t.Fatalf("a new period must still wait for the minimum jam gap, got %v and %+v", err, game.State())
	}
	if err := game.StartJam(111_000); err != nil {
		t.Fatal(err)
	}
	if state := game.State(); state.Phase != engine.PhaseJam || state.Period != 2 || state.Jam != 1 ||
		state.PeriodClock.ComputeDisplayMs(111_000) != 60_000 || state.JamStartLate {
		t.Fatalf("unexpected first jam of the second period: %+v", state)
	}
}

// Ported from CRG ScoreBoard GameImplTests.testPeriodClockEnd_duringLineup and testIntermissionClockEnd_lastPeriod, with one period so the expiry ends regulation. JamLine never ticks, so the expiry is realized at its instant by the next command.
func TestScoreboardOperatorClosesSinglePeriodWhenTimeExpiresDuringLineup(t *testing.T) {
	rules := engine.StandardFlatTrackRules()
	rules.Periods = 1
	rules.PeriodDurationMs = 60_000
	game := newGame(t, rules)
	if err := game.StartJam(1_000); err != nil {
		t.Fatal(err)
	}
	if err := game.EndJam(51_000); err != nil {
		t.Fatal(err)
	}
	before := game.State()
	if before.Phase != engine.PhaseLineup || before.LineupClock.ComputeDisplayMs(76_000) != 10_000 {
		t.Fatalf("the published lineup clock should cap at period expiry before any close command, got %+v", before)
	}
	if err := game.StartJam(50_000); !errors.Is(err, engine.ErrStaleTransition) || game.State() != before {
		t.Fatalf("a stale command must leave the state unchanged, got %v and %+v", err, game.State())
	}
	if err := game.StartJam(56_000); !errors.Is(err, engine.ErrLineupInProgress) || game.State() != before {
		t.Fatalf("normal start cannot bypass the lineup when remaining period time is short, got %v and %+v", err, game.State())
	}
	if err := game.StartJam(61_000); !errors.Is(err, engine.ErrInvalidTransition) || game.State() != before {
		t.Fatalf("a jam cannot start once the period expires, got %v and %+v", err, game.State())
	}
	if err := game.EndPeriod(76_000); err != nil {
		t.Fatal(err)
	}
	if state := game.State(); state.Phase != engine.PhaseRegulationEnded || state.PeriodClock.Running ||
		state.LineupClock.Running || state.LineupClock.BaseMs != 10_000 {
		t.Fatalf("lineup should stop at the period boundary, got %+v", state)
	}
	ended := game.State()
	if err := game.StartJam(180_000); !errors.Is(err, engine.ErrInvalidTransition) || game.State() != ended {
		t.Fatalf("a normal start must leave regulation closed, got %v and %+v", err, game.State())
	}
}

func TestScoreboardOperatorStartsNextJamAfterReportingPreviousEndLate(t *testing.T) {
	game := newGame(t, engine.StandardFlatTrackRules())
	if err := game.StartJam(1_000); err != nil {
		t.Fatal(err)
	}
	if err := game.EndJam(126_000); err != nil {
		t.Fatal(err)
	}
	lineup := game.State()
	if lineup.Phase != engine.PhaseLineup || lineup.LineupClock.ComputeDisplayMs(126_000) != 5_000 {
		t.Fatalf("lineup should already have five seconds elapsed, got %+v", lineup)
	}
	if err := game.StartJam(150_999); !errors.Is(err, engine.ErrLineupInProgress) {
		t.Fatalf("lineup should still have one millisecond remaining, got %v", err)
	}
	if err := game.StartJam(151_000); err != nil {
		t.Fatal(err)
	}
}

func TestScoreboardOperatorReportsJamEndAfterPeriodExpiredDuringLineup(t *testing.T) {
	rules := engine.StandardFlatTrackRules()
	rules.PeriodDurationMs = 123_000
	game := newGame(t, rules)
	if err := game.StartJam(1_000); err != nil {
		t.Fatal(err)
	}
	if err := game.EndJam(126_000); err != nil {
		t.Fatal(err)
	}
	if state := game.State(); state.Phase != engine.PhaseBetweenPeriods || state.PeriodClock.Running ||
		state.LineupClock.Running || state.LineupClock.BaseMs != 3_000 {
		t.Fatalf("lineup should stop three seconds after the jam expired, got %+v", state)
	}
}

// Ported from CRG ScoreBoard GameImplTests.testStartJam_jamRunning and testStopJam_lineupRunning.
func TestScoreboardOperatorRepeatsAStartOrStopToNoEffect(t *testing.T) {
	game := newGame(t, engine.StandardFlatTrackRules())
	must(t, game.StartJam(1_000))
	jam, undo := game.State(), game.UndoableTransitions()
	if err := game.StartJam(5_000); !errors.Is(err, engine.ErrInvalidTransition) || game.State() != jam || !slices.Equal(game.UndoableTransitions(), undo) {
		t.Fatalf("a second start should leave the running jam alone, got %v and %+v", err, game.State())
	}
	must(t, game.EndJam(11_000))
	lineup, undo := game.State(), game.UndoableTransitions()
	if err := game.EndJam(12_000); !errors.Is(err, engine.ErrInvalidTransition) || game.State() != lineup || !slices.Equal(game.UndoableTransitions(), undo) {
		t.Fatalf("a stop during lineup should leave the lineup running, got %v and %+v", err, game.State())
	}
}

// Ported from CRG ScoreBoard GameImplTests.testStopJam_duringPeriod, TeamImplTests.testStopJam, and TeamImplTests.testStartJam. CRG's lead team is also recorded as calling off the stopped jam, as in Team.stopJam.
func TestScoreboardOperatorEndsAJamAndItsScorecardsKeepLeadAndStarPass(t *testing.T) {
	game := newGame(t, engine.StandardFlatTrackRules())
	first := engine.JamID{Period: 1, Number: 1}
	must(t, game.StartJam(1_000))
	must(t, game.SetLead(first, engine.Away, true))
	must(t, game.RecordStarPass(first, engine.Home, 1))
	must(t, game.EndJam(16_000))
	state := game.State()
	if state.Phase != engine.PhaseLineup || !state.PeriodClock.Running || state.PeriodClock.StartedAtServerMs != 1_000 || state.JamClock.Running ||
		!state.LineupClock.Running || state.LineupClock.ComputeDisplayMs(16_000) != 0 {
		t.Fatalf("the period clock should keep running into a fresh lineup, got %+v", state)
	}
	home, away := scorecard(t, game, first, engine.Home), scorecard(t, game, first, engine.Away)
	if home.StarPassTrip != 1 || !away.Lead || !away.Calloff {
		t.Fatalf("the ended jam should keep its star pass and lead, got home %+v away %+v", home, away)
	}
	must(t, game.StartJam(46_000))
	second := engine.JamID{Period: 1, Number: 2}
	home, away = scorecard(t, game, second, engine.Home), scorecard(t, game, second, engine.Away)
	if home.StarPassTrip != 0 || away.Lead || away.Calloff || len(home.Trips) != 1 || len(away.Trips) != 1 {
		t.Fatalf("the next jam should start with fresh scorecards, got home %+v away %+v", home, away)
	}
	if home := scorecard(t, game, first, engine.Home); home.StarPassTrip != 1 {
		t.Fatalf("the previous jam should keep its star pass, got %+v", home)
	}
}

// Ported from CRG ScoreBoard GameImplTests.testIntermissionClockEnd_notLastPeriod and testIntermissionClockEnd_notLastPeriodContinueCountingJams; JamLine numbers the period's first jam at its start rather than at intermission end.
func TestJamNumbersFollowTheRulesetAcrossPeriods(t *testing.T) {
	for _, scenario := range []struct {
		name    string
		reset   bool
		wantJam int
	}{
		{name: "reset each period", reset: true, wantJam: 1},
		{name: "continue counting", reset: false, wantJam: 3},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			rules := shortPeriodRules()
			rules.ResetJamNumberEachPeriod = scenario.reset
			game := newGame(t, rules)
			must(t, game.StartJam(1_000))
			must(t, game.EndJam(11_000))
			must(t, game.StartJam(41_000))
			must(t, game.EndJam(70_000))
			must(t, game.StartJam(100_000))
			if state := game.State(); state.Period != 2 || state.Jam != scenario.wantJam {
				t.Fatalf("unexpected first jam of period two: %+v", state)
			}
			if _, ok := game.TeamJamScore(engine.JamID{Period: 2, Number: scenario.wantJam}, engine.Home); !ok {
				t.Fatal("the first jam of period two should have a scorecard")
			}
		})
	}
}

func TestNewGameRequiresPositiveDurationsAndAllowsZeroOptionalCounts(t *testing.T) {
	required := []struct {
		name   string
		mutate func(*engine.Ruleset)
	}{
		{"Periods", func(r *engine.Ruleset) { r.Periods = 0 }},
		{"PeriodDurationMs", func(r *engine.Ruleset) { r.PeriodDurationMs = 0 }},
		{"JamDurationMs", func(r *engine.Ruleset) { r.JamDurationMs = 0 }},
		{"LineupDurationMs", func(r *engine.Ruleset) { r.LineupDurationMs = 0 }},
		{"OvertimeLineupDurationMs", func(r *engine.Ruleset) { r.OvertimeLineupDurationMs = 0 }},
		{"PostTimeoutStartLimitMs", func(r *engine.Ruleset) { r.PostTimeoutStartLimitMs = 0 }},
		{"ShortPeriodThresholdMs", func(r *engine.Ruleset) { r.ShortPeriodThresholdMs = 0 }},
		{"PenaltyDurationMs", func(r *engine.Ruleset) { r.PenaltyDurationMs = 0 }},
		{"TeamTimeoutDurationMs", func(r *engine.Ruleset) { r.TeamTimeoutDurationMs = 0 }},
		{"SuddenScoringJamDurationMs", func(r *engine.Ruleset) { r.SuddenScoring = true; r.SuddenScoringJamDurationMs = 0 }},
		{"FoulOutLimitNegative", func(r *engine.Ruleset) { r.FoulOutLimit = -1 }},
		{"MaxRosterSizeNegative", func(r *engine.Ruleset) { r.MaxRosterSize = -1 }},
		{"MinEligibleSkatersNegative", func(r *engine.Ruleset) { r.MinEligibleSkaters = -1 }},
		{"SuddenScoringMinPointsDifferenceNegative", func(r *engine.Ruleset) { r.SuddenScoringMinPointsDifference = -1 }},
		{"SuddenScoringMaxTrailingPointsNegative", func(r *engine.Ruleset) { r.SuddenScoringMaxTrailingPoints = -1 }},
	}
	for _, tc := range required {
		t.Run(tc.name, func(t *testing.T) {
			r := engine.StandardFlatTrackRules()
			tc.mutate(&r)
			if _, err := engine.NewGame(r); !errors.Is(err, engine.ErrInvalidRuleset) {
				t.Fatalf("invalid %s should be rejected, got %v", tc.name, err)
			}
		})
	}
	rTrip := engine.StandardFlatTrackRules()
	rTrip.MaxPointsPerTrip = -1
	if _, err := engine.NewGame(rTrip); !errors.Is(err, engine.ErrInvalidTripLimit) {
		t.Fatalf("negative MaxPointsPerTrip must return ErrInvalidTripLimit, got %v", err)
	}
	rWin := engine.StandardFlatTrackRules()
	rWin.LateScoreCorrectionThresholdMs = -1
	if _, err := engine.NewGame(rWin); !errors.Is(err, engine.ErrInvalidScoreCorrectionWindow) {
		t.Fatalf("negative LateScoreCorrectionThresholdMs must return ErrInvalidScoreCorrectionWindow, got %v", err)
	}

	rules := engine.StandardFlatTrackRules()
	rules.TeamTimeouts = 0
	rules.OfficialReviewsPerPeriod = 0
	rules.MaxPointsPerTrip = 0
	rules.LateScoreCorrectionThresholdMs = 0
	rules.FoulOutLimit = 0
	rules.MaxRosterSize = 0
	rules.MinEligibleSkaters = 0
	rules.SuddenScoringJamDurationMs = 0
	game := newGame(t, rules)
	if st := game.State(); st.Teams[0].TimeoutsLeft != 0 || st.Teams[0].ReviewsLeft != 0 {
		t.Fatalf("explicit zero allowances should not be overwritten, got %+v", st.Teams[0])
	}
	must(t, game.StartJam(1_000))
	must(t, game.AdvanceTrip(engine.JamID{Period: 1, Number: 1}, engine.Home, 1))
	if err := game.SetTripScore(engine.JamID{Period: 1, Number: 1}, engine.Home, 2, engine.TripScore{BeforeStarPass: 1}); !errors.Is(err, engine.ErrInvalidTripScore) {
		t.Fatalf("explicit MaxPointsPerTrip=0 should reject 1 point, got %v", err)
	}
	if ids := game.JamIDs(); !slices.Equal(ids, []engine.JamID{{Period: 1, Number: 1}}) {
		t.Fatalf("JamIDs() = %+v", ids)
	}
}
