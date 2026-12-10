package contracts

import (
	"testing"

	"jamline/internal/engine"
)

func TestScoreboardOperatorSetsClocksDuringAnOfficialTimeout(t *testing.T) {
	rules := engine.StandardFlatTrackRules()
	rules.JamDurationMs = 90_000
	bout := newBout(t, rules)
	bout.StartJam(1_000)
	verifyPreTimeoutClockGuards(t, bout)
	bout.EndJam(41_000)
	bout.StartOfficialTimeout(43_000)
	verifyTimeoutClockCorrections(t, bout)
	verifyPostTimeoutClockRestart(t, bout, rules)
}

func verifyPreTimeoutClockGuards(t *testing.T, b *bout) {
	t.Helper()
	b.RefusesLeavingState(engine.ErrInvalidTransition, "officials must end the active jam before the timeout", func() { b.StartOfficialTimeout(40_000) })
}

func verifyTimeoutClockCorrections(t *testing.T, b *bout) {
	t.Helper()
	timeout := b.State()
	if timeout.Phase != engine.PhaseOfficialTimeout || timeout.PeriodClock.Running || timeout.JamClock.Running ||
		timeout.LineupClock.Running || timeout.LineupClock.BaseMs != 2_000 || !timeout.TimeoutClock.Running ||
		timeout.TimeoutClock.ComputeDisplayMs(53_000) != 10_000 {
		t.Fatalf("the timeout should stop the play clocks, got %+v", timeout)
	}
	b.RefusesLeavingState(engine.ErrStaleTransition, "a correction from before the timeout should fail", func() { b.SetPeriodClock(42_000, 70_000) })
	b.RefusesLeavingState(engine.ErrInvalidClockTime, "negative time should leave the clocks unchanged", func() { b.SetPeriodClock(44_000, -1) })
	b.SetPeriodClock(44_000, 70_000)
	b.SetNextJamClock(45_000, 45_000)
	b.RefusesLeavingState(engine.ErrInvalidClockTime, "zero next jam time must leave the correction intact", func() { b.SetNextJamClock(45_000, 0) })
}

func verifyPostTimeoutClockRestart(t *testing.T, b *bout, rules engine.Ruleset) {
	t.Helper()
	b.EndOfficialTimeout(53_000)
	waiting := b.State()
	if waiting.Phase != engine.PhaseAfterTimeout || waiting.PeriodClock.Running || waiting.TimeoutClock.Running ||
		waiting.PeriodClock.ComputeDisplayMs(70_000) != 70_000 || waiting.NextJamTimeMs != 45_000 {
		t.Fatalf("corrected values should hold until the next whistle, got %+v", waiting)
	}
	b.StartJam(71_000)
	if state := b.State(); state.Phase != engine.PhaseJam || state.Period != 1 || state.Jam != 2 ||
		state.PeriodClock.ComputeDisplayMs(72_000) != 69_000 || state.JamClock.ComputeDisplayMs(72_000) != 44_000 ||
		state.NextJamTimeMs != 0 {
		t.Fatalf("the next whistle should start both corrected clocks, got %+v", state)
	}
	b.EndJam(77_000)
	b.StartJam(107_000)
	if state := b.State(); state.JamClock.BaseMs != rules.JamDurationMs {
		t.Fatalf("later jams should use the ruleset duration, got %+v", state)
	}
}

func TestOfficialsUseTimeoutToCorrectAnExpiredPeriodClock(t *testing.T) {
	rules := engine.StandardFlatTrackRules()
	rules.Periods = 1
	rules.PeriodDurationMs = 60_000
	bout := newBout(t, rules)
	bout.StartJam(1_000)
	bout.EndJam(65_000)
	if state := bout.State(); state.Phase != engine.PhaseRegulationEnded {
		t.Fatalf("expected the expired period to close, got %+v", state)
	}
	bout.StartOfficialTimeout(66_000)
	bout.EndOfficialTimeout(67_000)
	if state := bout.State(); state.Phase != engine.PhaseRegulationEnded {
		t.Fatalf("a period left at zero should stay closed, got %+v", state)
	}
	bout.StartOfficialTimeout(68_000)
	bout.SetPeriodClock(69_000, 20_000)
	bout.EndOfficialTimeout(70_000)
	bout.StartJam(95_000)
	if state := bout.State(); state.Phase != engine.PhaseJam || state.Period != 1 || state.Jam != 2 ||
		state.PeriodClock.ComputeDisplayMs(95_000) != 20_000 {
		t.Fatalf("the correction should restore time to the same period, got %+v", state)
	}
}

func TestScoreboardOperatorSetsNextJamClockBetweenPeriods(t *testing.T) {
	rules := engine.StandardFlatTrackRules()
	rules.PeriodDurationMs = 60_000
	bout := newBout(t, rules)
	bout.StartJam(1_000)
	bout.EndJam(65_000)
	bout.StartOfficialTimeout(66_000)
	bout.SetNextJamClock(67_000, 45_000)
	bout.EndOfficialTimeout(68_000)
	bout.StartJam(180_000)
	if state := bout.State(); state.Period != 2 || state.Jam != 1 || state.JamClock.BaseMs != 45_000 || state.NextJamTimeMs != 0 {
		t.Fatalf("the first jam of period two should use the corrected time, got %+v", state)
	}
}

func TestScoreboardOperatorStartsOfficialTimeoutAfterLineupExpires(t *testing.T) {
	rules := engine.StandardFlatTrackRules()
	rules.PeriodDurationMs = 60_000
	bout := newBout(t, rules)
	bout.StartJam(1_000)
	bout.EndJam(51_000)
	bout.StartOfficialTimeout(76_000)
	if state := bout.State(); state.LineupClock.Running || state.LineupClock.BaseMs != 10_000 ||
		state.PeriodClock.BaseMs != 0 || state.TimeoutClock.StartedAtServerMs != 76_000 {
		t.Fatalf("lineup should stop when the period expires, while the timeout starts when called, got %+v", state)
	}
	bout.EndOfficialTimeout(80_000)
	if state := bout.State(); state.Phase != engine.PhaseBetweenPeriods || state.LineupClock.BaseMs != 10_000 {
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
			bout := newBout(t, rules)
			bout.StartJam(1_000)
			bout.EndJam(40_000)
			bout.StartOfficialTimeout(42_000)
			bout.EndOfficialTimeout(scenario.timeoutEndedAtMs)
			if scenario.wantEarly {
				bout.RefusesLeavingState(engine.ErrLineupInProgress, "the minimum gap must elapse before the restart", func() { bout.StartJam(scenario.startAtMs) })
				return
			}
			bout.StartJam(scenario.startAtMs)
			if state := bout.State(); state.JamStartLate != scenario.wantLate || state.PeriodClock.StartedAtServerMs != scenario.startAtMs {
				t.Fatalf("late warning should reflect the configured timeout limit, got %+v", state)
			}
		})
	}
}

func TestOfficialsCanEndAPeriodAfterTimeout(t *testing.T) {
	runShortPeriodAfterTimeoutCase(t, 52_000)
}

func runShortPeriodAfterTimeoutCase(t *testing.T, jamEndedMs int64) {
	t.Helper()
	rules := engine.StandardFlatTrackRules()
	rules.PeriodDurationMs = 60_000
	rules.ShortPeriodThresholdMs = 10_000
	bout := newBout(t, rules)
	bout.StartJam(1_000)
	bout.EndJam(jamEndedMs)
	bout.StartOfficialTimeout(53_000)
	bout.EndOfficialTimeout(80_000)
	bout.EndPeriod(81_000)
	closed := bout.State()
	if closed.Phase != engine.PhaseBetweenPeriods || closed.PeriodClock.Running || closed.PeriodClock.BaseMs != 8_000 {
		t.Fatalf("closing a short period should preserve its remaining time, got %+v", closed)
	}
	bout.StartOfficialTimeout(82_000)
	bout.SetPeriodClock(83_000, closed.PeriodClock.BaseMs)
	bout.EndOfficialTimeout(84_000)
	if state := bout.State(); state.Phase != engine.PhaseBetweenPeriods || state.PeriodClock != closed.PeriodClock {
		t.Fatalf("a later correction should leave the period closed, got %+v", state)
	}
	bout.StartJam(180_000)
	if state := bout.State(); state.Period != 2 || state.Jam != 1 || state.PeriodClock.BaseMs != rules.PeriodDurationMs {
		t.Fatalf("the next start should begin a fresh period, got %+v", state)
	}
}

func TestOfficialsCanClosePeriodWithCorrectedTime(t *testing.T) {
	rules := engine.StandardFlatTrackRules()
	rules.PeriodDurationMs = 60_000
	bout := newBout(t, rules)
	bout.StartJam(1_000)
	bout.EndJam(30_000)
	bout.StartOfficialTimeout(30_000)
	bout.SetPeriodClock(50_000, 20_000)
	bout.EndOfficialTimeout(60_000)
	bout.EndPeriod(61_000)
	if state := bout.State(); state.Phase != engine.PhaseBetweenPeriods || state.PeriodClock.BaseMs != 20_000 {
		t.Fatalf("the period should close with the corrected time, got %+v", state)
	}
}

func TestClockSettingGuardsAndPostTimeoutBoundary(t *testing.T) {
	rules := injuryRules()
	bout := newBout(t, rules)
	bout.StartJam(1_000)
	bout.EndJam(11_000)
	bout.StartOfficialTimeout(11_000)
	bout.SetPeriodClock(12_000, rules.PeriodDurationMs+1)
	bout.MarksInjuryContinuation(13_000, true)
	bout.SetNextJamClock(14_000, 45_000)
	if state := bout.State(); state.InjuryContinuationUpcoming || state.NextJamTimeMs != 45_000 {
		t.Fatalf("SetNextJamClock should override continuation with custom jam duration, got %+v", state)
	}
	bout.EndOfficialTimeout(16_000)
	if state := bout.State(); state.Phase != engine.PhaseAfterTimeout {
		t.Fatalf("expected PhaseAfterTimeout, got %+v", state)
	}
}

func TestPostTimeoutStartWindowAtZeroGapEnforces30sLimit(t *testing.T) {
	bout := newBout(t, engine.StandardFlatTrackRules())
	bout.StartJam(1_000)
	bout.EndJam(11_000)
	bout.StartOfficialTimeout(11_000)
	bout.EndOfficialTimeout(11_000)
	// gapAtTimeoutEndMs == 0: 30_000 - 0 == 30_000, which must NOT shift the warning window past 30s (ENG-E10).
	bout.StartJam(41_000)
	if bout.State().JamStartLate {
		t.Fatal("starting at exactly 30s after timeout end should not be late")
	}

	late := newBout(t, engine.StandardFlatTrackRules())
	late.StartJam(1_000)
	late.EndJam(11_000)
	late.StartOfficialTimeout(11_000)
	late.EndOfficialTimeout(11_000)
	late.StartJam(41_001)
	if !late.State().JamStartLate {
		t.Fatal("starting 30_001ms after timeout end with gapAtTimeoutEndMs=0 must flag JamStartLate")
	}
}
