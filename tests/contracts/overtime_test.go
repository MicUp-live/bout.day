package contracts

import (
	"testing"

	"jamline/internal/engine"
)

func TestOfficialsOrderUntiedOvertime(t *testing.T) {
	b := newBout(t, shortPeriodRules())
	ended := b.EndRegulation()
	b.Jam(2, 1).Home().CompletesInitialTripThenScores(3)
	b.StartOvertime(ended + 5000)
	if !b.State().InOvertime || b.Score().Home != 3 {
		t.Fatal("untied overtime lost score")
	}
}

// Ported from CRG ScoreBoard GameImplTests.testStartOvertime_default.
func TestScoreboardOperatorStartsOvertimeAfterRegulation(t *testing.T) {
	bout := newBout(t, shortPeriodRules())
	ended := bout.EndRegulation()
	bout.StartOvertime(ended + 5_000)
	state := bout.State()
	if state.Phase != engine.PhaseLineup || !state.InOvertime || state.Period != 2 || state.PeriodClock.Running || state.JamClock.Running ||
		!state.LineupClock.Running || state.LineupClock.MaxMs != 60_000 || state.TimeoutClock.Running {
		t.Fatalf("unexpected overtime lineup: %+v", state)
	}
	if got := bout.UndoableTransitions()[0]; got != engine.TransitionStartOvertime {
		t.Fatalf("undo label = %v", got)
	}
	bout.StartJam(ended + 65_000)
	jam := bout.State()
	if jam.Phase != engine.PhaseJam || jam.Period != 2 || jam.Jam != 2 || !jam.InOvertime || jam.JamStartLate ||
		jam.JamClock.MaxMs != 120_000 || jam.PeriodClock.Running || jam.PeriodClock.BaseMs != 0 {
		t.Fatalf("unexpected overtime jam: %+v", jam)
	}
	bout.EndJam(ended + 90_000)
	if state := bout.State(); state.Phase != engine.PhaseRegulationEnded || state.InOvertime {
		t.Fatalf("the bout should return to the end of regulation after the overtime jam, got %+v", state)
	}
	bout.StartOvertime(ended + 95_000)
}

func TestScorekeeperScoresTheInitialTripInOvertime(t *testing.T) {
	bout := newBout(t, shortPeriodRules())
	home := bout.StartOvertimeJam().Home()
	home.Trip(1).Scores(3)
	scorecard, _ := home.LookupScorecard()
	if !scorecard.ImmediateScoring || scorecard.Lead || bout.Score().Home != 3 {
		t.Fatalf("unexpected overtime scorecard %+v and score %+v", scorecard, bout.Score())
	}
}

// Ported from CRG ScoreBoard GameImplTests.testStartOvertime_fromTimeout.
func TestScoreboardOperatorStartsOvertimeFromATimeout(t *testing.T) {
	bout := newBout(t, shortPeriodRules())
	ended := bout.EndRegulation()
	bout.StartOfficialTimeout(ended + 2_000)
	bout.StartOvertime(ended + 10_000)
	state := bout.State()
	if state.Phase != engine.PhaseLineup || !state.InOvertime || state.TimeoutClock.Running || state.TimeoutClock.BaseMs != 8_000 {
		t.Fatalf("overtime should end the timeout and start the lineup, got %+v", state)
	}
}

func TestScoreboardOperatorCannotStartOvertimeDuringAJamOrBeforeStart(t *testing.T) {
	bout := newBout(t, shortPeriodRules())
	bout.Refuses(engine.ErrInvalidTransition, "overtime is unavailable before the bout starts", func() { bout.StartOvertime(500) })
	bout.StartJam(1_000)
	bout.Refuses(engine.ErrInvalidTransition, "overtime is unavailable during a jam", func() { bout.StartOvertime(10_000) })
	if bout.State().InOvertime {
		t.Fatalf("overtime is unavailable during a jam, got %+v", bout.State())
	}
}

func TestScoreboardOperatorCallsATimeoutDuringOvertimeLineup(t *testing.T) {
	bout := newBout(t, shortPeriodRules())
	ended := bout.EndRegulation()
	bout.StartOvertime(ended)
	bout.StartOfficialTimeout(ended + 20_000)
	if state := bout.State(); state.Phase != engine.PhaseOfficialTimeout || !state.InOvertime || state.LineupClock.Running ||
		state.LineupClock.BaseMs != 20_000 || state.PeriodClock.Running || state.PeriodClock.BaseMs != 0 {
		t.Fatalf("the timeout should pause the overtime lineup without closing the period, got %+v", state)
	}
	bout.EndOfficialTimeout(ended + 50_000)
	if state := bout.State(); state.Phase != engine.PhaseAfterTimeout || !state.InOvertime || state.Period != 2 ||
		state.PeriodClock.Running || state.PeriodClock.BaseMs != 0 || state.TimeoutClock.Running {
		t.Fatalf("ending the timeout should leave overtime open, got %+v", state)
	}
	bout.ClockUndo(ended + 51_000)
	if state := bout.State(); state.Phase != engine.PhaseOfficialTimeout || !state.InOvertime || !state.TimeoutClock.Running {
		t.Fatalf("undo should restore the overtime timeout, got %+v", state)
	}
	bout.EndOfficialTimeout(ended + 52_000)
	bout.StartJam(ended + 60_000)
	jam := bout.State()
	scorecard, _ := bout.Jam(2, 2).Home().LookupScorecard()
	if jam.Phase != engine.PhaseJam || jam.Period != 2 || jam.Jam != 2 || !jam.InOvertime || jam.JamStartLate ||
		jam.JamClock.MaxMs != 120_000 || jam.PeriodClock.Running || jam.PeriodClock.BaseMs != 0 || !scorecard.ImmediateScoring {
		t.Fatalf("the next jam should be overtime after the timeout, got %+v %+v", jam, scorecard)
	}
	bout.ClockUndo(ended + 61_000)
	bout.StartJam(ended + 82_001)
	if state := bout.State(); !state.InOvertime || !state.JamStartLate {
		t.Fatalf("starting more than 30s after the timeout should be late, got %+v", state)
	}
}

func TestStartOvertimeAllowsUntiedOrEarlyDecisionByOfficials(t *testing.T) {
	untied := newBout(t, shortPeriodRules())
	untied.StartJam(1_000)
	untied.EndJam(70_000)
	untied.StartJam(100_000)
	untied.Jam(2, 1).Home().CompletesInitialTripThenScores(4)
	untied.EndJam(170_000)
	untied.StartOvertime(171_000)
	if state := untied.State(); !state.InOvertime || state.Phase != engine.PhaseLineup {
		t.Fatalf("expected overtime lineup, got %+v", state)
	}
}

func TestStartOvertimeAllowedWhenTiedFinalPeriodEndedEarly(t *testing.T) {
	bout := newBout(t, shortPeriodRules())
	bout.StartJam(1_000)
	bout.EndJam(70_000)
	bout.StartJam(100_000)
	// End Jam 2 after 41s of a 60s period so 19s remain (<30s lineup -> officials may end the period after an OTO).
	bout.EndJam(141_000)
	bout.StartOfficialTimeout(141_000)
	bout.EndOfficialTimeout(142_000)
	bout.EndPeriod(143_000)
	bout.StartOvertime(144_000)
	if state := bout.State(); !state.InOvertime || state.PeriodClock.ComputeDisplayMs(144_000) != 19_000 {
		t.Fatalf("expected overtime to start and preserve 19s stopped period clock, got %+v", state)
	}
}
