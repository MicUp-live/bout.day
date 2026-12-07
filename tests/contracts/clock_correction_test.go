package contracts

import (
	"errors"
	"testing"

	"jamline/internal/engine"
)

func TestScoreboardOperatorSetsClocksDuringAnOfficialTimeout(t *testing.T) {
	rules := engine.StandardFlatTrackRules()
	rules.JamDurationMs = 90_000
	game := newGame(t, rules)
	if err := game.StartJam(1_000); err != nil {
		t.Fatal(err)
	}
	verifyPreTimeoutClockGuards(t, game)
	if err := game.EndJam(41_000); err != nil {
		t.Fatal(err)
	}
	if err := game.SetNextJamClock(42_000, 45_000); !errors.Is(err, engine.ErrInvalidTransition) {
		t.Fatalf("a stopped jam clock alone should not enable correction, got %v", err)
	}
	if err := game.StartOfficialTimeout(43_000); err != nil {
		t.Fatal(err)
	}
	verifyTimeoutClockCorrections(t, game)
	verifyPostTimeoutClockRestart(t, game, rules)
}

func verifyPreTimeoutClockGuards(t *testing.T, game *engine.Game) {
	t.Helper()
	active := game.State()
	if err := game.SetPeriodClock(40_000, 70_000); !errors.Is(err, engine.ErrInvalidTransition) {
		t.Fatalf("setting the running period clock should fail, got %v", err)
	}
	if err := game.SetNextJamClock(40_000, 45_000); !errors.Is(err, engine.ErrInvalidTransition) {
		t.Fatalf("setting jam time during a jam should fail, got %v", err)
	}
	if err := game.StartOfficialTimeout(40_000); !errors.Is(err, engine.ErrInvalidTransition) || game.State() != active {
		t.Fatalf("officials must end the active jam before the timeout, got %v and %+v", err, game.State())
	}
}

func verifyTimeoutClockCorrections(t *testing.T, game *engine.Game) {
	t.Helper()
	timeout := game.State()
	if timeout.Phase != engine.PhaseOfficialTimeout || timeout.PeriodClock.Running || timeout.JamClock.Running ||
		timeout.LineupClock.Running || timeout.LineupClock.BaseMs != 2_000 || !timeout.TimeoutClock.Running ||
		timeout.TimeoutClock.ComputeDisplayMs(53_000) != 10_000 {
		t.Fatalf("the timeout should stop the play clocks, got %+v", timeout)
	}
	if err := game.SetPeriodClock(42_000, 70_000); !errors.Is(err, engine.ErrStaleTransition) || game.State() != timeout {
		t.Fatalf("a correction from before the timeout should fail, got %v and %+v", err, game.State())
	}
	if err := game.SetPeriodClock(44_000, -1); !errors.Is(err, engine.ErrInvalidClockTime) || game.State() != timeout {
		t.Fatalf("negative time should leave the clocks unchanged, got %v and %+v", err, game.State())
	}
	if err := game.SetPeriodClock(44_000, 70_000); err != nil {
		t.Fatal(err)
	}
	if err := game.SetNextJamClock(45_000, 45_000); err != nil {
		t.Fatal(err)
	}
	corrected := game.State()
	if err := game.SetNextJamClock(45_000, 90_001); !errors.Is(err, engine.ErrInvalidClockTime) || game.State() != corrected {
		t.Fatalf("a time above the ruleset maximum must leave the correction intact, got %v and %+v", err, game.State())
	}
	if err := game.StartJam(46_000); !errors.Is(err, engine.ErrInvalidTransition) {
		t.Fatalf("a jam cannot start during the timeout, got %v", err)
	}
}

func verifyPostTimeoutClockRestart(t *testing.T, game *engine.Game, rules engine.Ruleset) {
	t.Helper()
	if err := game.EndOfficialTimeout(53_000); err != nil {
		t.Fatal(err)
	}
	waiting := game.State()
	if waiting.Phase != engine.PhaseAfterTimeout || waiting.PeriodClock.Running || waiting.TimeoutClock.Running ||
		waiting.PeriodClock.ComputeDisplayMs(70_000) != 70_000 || waiting.NextJamTimeMs != 45_000 {
		t.Fatalf("corrected values should hold until the next whistle, got %+v", waiting)
	}
	if err := game.SetPeriodClock(54_000, 80_000); !errors.Is(err, engine.ErrInvalidTransition) || game.State() != waiting {
		t.Fatalf("corrections should be locked as soon as the timeout ends, got %v and %+v", err, game.State())
	}
	if err := game.StartJam(71_000); err != nil {
		t.Fatal(err)
	}
	if state := game.State(); state.Phase != engine.PhaseJam || state.Period != 1 || state.Jam != 2 ||
		state.PeriodClock.ComputeDisplayMs(72_000) != 69_000 || state.JamClock.ComputeDisplayMs(72_000) != 44_000 ||
		state.NextJamTimeMs != 0 {
		t.Fatalf("the next whistle should start both corrected clocks, got %+v", state)
	}
	if err := game.EndJam(77_000); err != nil {
		t.Fatal(err)
	}
	if err := game.StartJam(107_000); err != nil {
		t.Fatal(err)
	}
	if state := game.State(); state.JamClock.BaseMs != rules.JamDurationMs {
		t.Fatalf("later jams should use the ruleset duration, got %+v", state)
	}
}

func TestOfficialsUseTimeoutToCorrectAnExpiredPeriodClock(t *testing.T) {
	rules := engine.StandardFlatTrackRules()
	rules.Periods = 1
	rules.PeriodDurationMs = 60_000
	game := newGame(t, rules)
	if err := game.StartJam(1_000); err != nil {
		t.Fatal(err)
	}
	if err := game.EndJam(65_000); err != nil {
		t.Fatal(err)
	}
	if state := game.State(); state.Phase != engine.PhaseRegulationEnded {
		t.Fatalf("expected the expired period to close, got %+v", state)
	}
	if err := game.StartOfficialTimeout(66_000); err != nil {
		t.Fatal(err)
	}
	if err := game.EndOfficialTimeout(67_000); err != nil {
		t.Fatal(err)
	}
	if state := game.State(); state.Phase != engine.PhaseRegulationEnded {
		t.Fatalf("a period left at zero should stay closed, got %+v", state)
	}
	if err := game.StartOfficialTimeout(68_000); err != nil {
		t.Fatal(err)
	}
	if err := game.SetPeriodClock(69_000, 20_000); err != nil {
		t.Fatal(err)
	}
	if err := game.EndOfficialTimeout(70_000); err != nil {
		t.Fatal(err)
	}
	if err := game.StartJam(95_000); err != nil {
		t.Fatal(err)
	}
	if state := game.State(); state.Phase != engine.PhaseJam || state.Period != 1 || state.Jam != 2 ||
		state.PeriodClock.ComputeDisplayMs(95_000) != 20_000 {
		t.Fatalf("the correction should restore time to the same period, got %+v", state)
	}
}

func TestScoreboardOperatorSetsNextJamClockBetweenPeriods(t *testing.T) {
	rules := engine.StandardFlatTrackRules()
	rules.PeriodDurationMs = 60_000
	game := newGame(t, rules)
	if err := game.StartJam(1_000); err != nil {
		t.Fatal(err)
	}
	if err := game.EndJam(65_000); err != nil {
		t.Fatal(err)
	}
	if err := game.StartOfficialTimeout(66_000); err != nil {
		t.Fatal(err)
	}
	if err := game.SetNextJamClock(67_000, 45_000); err != nil {
		t.Fatal(err)
	}
	if err := game.EndOfficialTimeout(68_000); err != nil {
		t.Fatal(err)
	}
	if err := game.StartJam(180_000); err != nil {
		t.Fatal(err)
	}
	if state := game.State(); state.Period != 2 || state.Jam != 1 || state.JamClock.BaseMs != 45_000 || state.NextJamTimeMs != 0 {
		t.Fatalf("the first jam of period two should use the corrected time, got %+v", state)
	}
}

func TestScoreboardOperatorStartsOfficialTimeoutAfterLineupExpires(t *testing.T) {
	rules := engine.StandardFlatTrackRules()
	rules.PeriodDurationMs = 60_000
	game := newGame(t, rules)
	if err := game.StartJam(1_000); err != nil {
		t.Fatal(err)
	}
	if err := game.EndJam(51_000); err != nil {
		t.Fatal(err)
	}
	if err := game.StartOfficialTimeout(76_000); err != nil {
		t.Fatal(err)
	}
	if state := game.State(); state.LineupClock.Running || state.LineupClock.BaseMs != 10_000 ||
		state.PeriodClock.BaseMs != 0 || state.TimeoutClock.StartedAtServerMs != 76_000 {
		t.Fatalf("lineup should stop when the period expires, while the timeout starts when called, got %+v", state)
	}
	if err := game.EndOfficialTimeout(80_000); err != nil {
		t.Fatal(err)
	}
	if state := game.State(); state.Phase != engine.PhaseBetweenPeriods || state.LineupClock.BaseMs != 10_000 {
		t.Fatalf("the closed period should retain the elapsed lineup time, got %+v", state)
	}
}

func TestScoreboardOperatorCanUseACustomStartWindowAfterTimeout(t *testing.T) {
	for _, scenario := range []struct {
		name             string
		timeoutEndedAtMs int64
		startAtMs        int64
		wantEarly        bool
		wantLate         bool
	}{
		{name: "immediately after a long timeout", timeoutEndedAtMs: 72_000, startAtMs: 72_000},
		{name: "at the limit", timeoutEndedAtMs: 72_000, startAtMs: 82_000},
		{name: "past the limit", timeoutEndedAtMs: 72_000, startAtMs: 82_001, wantLate: true},
		{name: "warning window overlaps minimum gap", timeoutEndedAtMs: 65_000, startAtMs: 75_001, wantLate: true},
		{name: "short timeout allows early start on whistle", timeoutEndedAtMs: 45_000, startAtMs: 69_999},
		{name: "short timeout allows an on-time start", timeoutEndedAtMs: 45_000, startAtMs: 70_001},
		{name: "past an adjusted limit", timeoutEndedAtMs: 45_000, startAtMs: 80_001, wantLate: true},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			rules := engine.StandardFlatTrackRules()
			rules.PostTimeoutStartLimitMs = 10_000
			game := newGame(t, rules)
			if err := game.StartJam(1_000); err != nil {
				t.Fatal(err)
			}
			if err := game.EndJam(40_000); err != nil {
				t.Fatal(err)
			}
			if err := game.StartOfficialTimeout(42_000); err != nil {
				t.Fatal(err)
			}
			if err := game.EndOfficialTimeout(scenario.timeoutEndedAtMs); err != nil {
				t.Fatal(err)
			}
			waiting := game.State()
			err := game.StartJam(scenario.startAtMs)
			if scenario.wantEarly {
				if !errors.Is(err, engine.ErrLineupInProgress) || game.State() != waiting {
					t.Fatalf("the minimum gap must elapse before the restart, got %v and %+v", err, game.State())
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if state := game.State(); state.JamStartLate != scenario.wantLate || state.PeriodClock.StartedAtServerMs != scenario.startAtMs {
				t.Fatalf("late warning should reflect the configured timeout limit, got %+v", state)
			}
		})
	}
}

func TestOfficialsCanEndAShortPeriodAfterTimeout(t *testing.T) {
	for _, scenario := range []struct {
		name       string
		jamEndedMs int64
		canEnd     bool
	}{
		{name: "below the threshold at jam end", jamEndedMs: 52_000, canEnd: true},
		{name: "below the threshold only at timeout", jamEndedMs: 51_000},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			runShortPeriodAfterTimeoutCase(t, scenario.jamEndedMs, scenario.canEnd)
		})
	}
}

func runShortPeriodAfterTimeoutCase(t *testing.T, jamEndedMs int64, canEnd bool) {
	t.Helper()
	rules := engine.StandardFlatTrackRules()
	rules.PeriodDurationMs = 60_000
	rules.ShortPeriodThresholdMs = 10_000
	game := newGame(t, rules)
	if err := game.StartJam(1_000); err != nil {
		t.Fatal(err)
	}
	if err := game.EndJam(jamEndedMs); err != nil {
		t.Fatal(err)
	}
	if err := game.StartOfficialTimeout(53_000); err != nil {
		t.Fatal(err)
	}
	if err := game.EndOfficialTimeout(80_000); err != nil {
		t.Fatal(err)
	}
	waiting := game.State()
	err := game.EndPeriod(81_000)
	if !canEnd {
		if !errors.Is(err, engine.ErrInvalidTransition) || game.State() != waiting {
			t.Fatalf("the rule uses the time remaining at jam end, got %v and %+v", err, game.State())
		}
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	closed := game.State()
	if closed.Phase != engine.PhaseBetweenPeriods || closed.PeriodClock.Running || closed.PeriodClock.BaseMs != 8_000 {
		t.Fatalf("closing a short period should preserve its remaining time, got %+v", closed)
	}
	if err := game.StartOfficialTimeout(82_000); err != nil {
		t.Fatal(err)
	}
	if err := game.SetPeriodClock(83_000, closed.PeriodClock.BaseMs); err != nil {
		t.Fatal(err)
	}
	if err := game.EndOfficialTimeout(84_000); err != nil {
		t.Fatal(err)
	}
	if state := game.State(); state.Phase != engine.PhaseBetweenPeriods || state.PeriodClock != closed.PeriodClock {
		t.Fatalf("a later correction should leave the period closed, got %+v", state)
	}
	if err := game.StartJam(180_000); err != nil {
		t.Fatal(err)
	}
	if state := game.State(); state.Period != 2 || state.Jam != 1 || state.PeriodClock.BaseMs != rules.PeriodDurationMs {
		t.Fatalf("the next start should begin a fresh period, got %+v", state)
	}
}

func TestOfficialsUseCorrectedTimeAtJamEndToDecideWhetherToClosePeriod(t *testing.T) {
	for _, scenario := range []struct {
		name         string
		jamEndedAtMs int64
		lineupMs     int64
		correctedMs  int64
		canEnd       bool
	}{
		{name: "correction makes the period short", jamEndedAtMs: 30_000, correctedMs: 20_000, canEnd: true},
		{name: "count elapsed lineup in the corrected jam-end time", jamEndedAtMs: 30_000, lineupMs: 10_000, correctedMs: 20_000},
		{name: "correction makes the period too long", jamEndedAtMs: 32_000, correctedMs: 31_000},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			rules := engine.StandardFlatTrackRules()
			rules.PeriodDurationMs = 60_000
			game := newGame(t, rules)
			if err := game.StartJam(1_000); err != nil {
				t.Fatal(err)
			}
			if err := game.EndJam(scenario.jamEndedAtMs); err != nil {
				t.Fatal(err)
			}
			if err := game.StartOfficialTimeout(scenario.jamEndedAtMs + scenario.lineupMs); err != nil {
				t.Fatal(err)
			}
			if err := game.SetPeriodClock(50_000, scenario.correctedMs); err != nil {
				t.Fatal(err)
			}
			if err := game.EndOfficialTimeout(60_000); err != nil {
				t.Fatal(err)
			}
			waiting := game.State()
			err := game.EndPeriod(61_000)
			if !scenario.canEnd {
				if !errors.Is(err, engine.ErrInvalidTransition) || game.State() != waiting {
					t.Fatalf("corrected jam-end time should prevent closure, got %v and %+v", err, game.State())
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if state := game.State(); state.Phase != engine.PhaseBetweenPeriods || state.PeriodClock.BaseMs != scenario.correctedMs {
				t.Fatalf("the period should close with the corrected time, got %+v", state)
			}
		})
	}
}

func TestClockSettingGuardsAndPostTimeoutBoundary(t *testing.T) {
	rules := injuryRules()
	game := newGame(t, rules)
	// SetPeriodClock upper bound (ENG-E07) and continuation / postTimeoutStartLate boundaries (ENG-E06, ENG-E10).
	must(t, game.StartJam(1_000))
	must(t, game.EndJam(11_000))
	must(t, game.StartOfficialTimeout(11_000))
	if err := game.SetPeriodClock(12_000, rules.PeriodDurationMs+1); !errors.Is(err, engine.ErrInvalidClockTime) {
		t.Fatalf("SetPeriodClock above PeriodDurationMs should fail, got %v", err)
	}
	must(t, game.SetInjuryContinuationUpcoming(13_000, true))
	if err := game.SetNextJamClock(14_000, 45_000); !errors.Is(err, engine.ErrInvalidTransition) {
		t.Fatalf("SetNextJamClock during injury continuation should fail, got %v", err)
	}
	must(t, game.SetInjuryContinuationUpcoming(15_000, false))
	must(t, game.EndOfficialTimeout(16_000))
	if state := game.State(); state.Phase != engine.PhaseAfterTimeout {
		t.Fatalf("expected PhaseAfterTimeout, got %+v", state)
	}
}

func TestPostTimeoutStartWindowAtZeroGapEnforces30sLimit(t *testing.T) {
	game := newGame(t, engine.StandardFlatTrackRules())
	must(t, game.StartJam(1_000))
	must(t, game.EndJam(11_000))
	must(t, game.StartOfficialTimeout(11_000))
	must(t, game.EndOfficialTimeout(11_000))
	// gapAtTimeoutEndMs == 0: 30_000 - 0 == 30_000, which must NOT shift the warning window past 30s (ENG-E10).
	must(t, game.StartJam(41_000))
	if game.State().JamStartLate {
		t.Fatal("starting at exactly 30s after timeout end should not be late")
	}

	late := newGame(t, engine.StandardFlatTrackRules())
	must(t, late.StartJam(1_000))
	must(t, late.EndJam(11_000))
	must(t, late.StartOfficialTimeout(11_000))
	must(t, late.EndOfficialTimeout(11_000))
	must(t, late.StartJam(41_001))
	if !late.State().JamStartLate {
		t.Fatal("starting 30_001ms after timeout end with gapAtTimeoutEndMs=0 must flag JamStartLate")
	}
}
