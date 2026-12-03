package contracts

import (
	"errors"
	"testing"

	"jamline/internal/engine"
)

func shortPeriodRules() engine.Ruleset {
	rules := engine.StandardFlatTrackRules()
	rules.PeriodDurationMs = 60_000
	return rules
}

// endRegulation plays one jam per period that outlasts the period clock and returns the regulation end time.
func endRegulation(t *testing.T, game *engine.Game) int64 {
	t.Helper()
	must(t, game.StartJam(1_000))
	must(t, game.EndJam(70_000))
	must(t, game.StartJam(100_000))
	must(t, game.EndJam(170_000))
	if state := game.State(); state.Phase != engine.PhaseRegulationEnded || state.PeriodClock.ComputeDisplayMs(170_000) != 0 {
		t.Fatalf("regulation should be over, got %+v", state)
	}
	return 170_000
}

// Ported from CRG ScoreBoard GameImplTests.testStartOvertime_default.
func TestScoreboardOperatorStartsOvertimeAfterRegulation(t *testing.T) {
	game := newGame(t, shortPeriodRules())
	ended := endRegulation(t, game)
	must(t, game.StartOvertime(ended+5_000))
	state := game.State()
	if state.Phase != engine.PhaseLineup || !state.InOvertime || state.Period != 2 || state.PeriodClock.Running || state.JamClock.Running ||
		!state.LineupClock.Running || state.LineupClock.MaxMs != 60_000 || state.TimeoutClock.Running {
		t.Fatalf("unexpected overtime lineup: %+v", state)
	}
	if got := game.UndoableTransitions()[0]; got != engine.TransitionStartOvertime {
		t.Fatalf("undo label = %v", got)
	}
	if err := game.StartJam(ended + 64_999); !errors.Is(err, engine.ErrLineupInProgress) {
		t.Fatalf("the overtime jam should wait for the overtime lineup, got %v", err)
	}
	must(t, game.StartJam(ended+65_000))
	jam := game.State()
	if jam.Phase != engine.PhaseJam || jam.Period != 2 || jam.Jam != 2 || !jam.InOvertime || jam.JamStartLate ||
		jam.JamClock.MaxMs != 120_000 || jam.PeriodClock.Running || jam.PeriodClock.BaseMs != 0 {
		t.Fatalf("unexpected overtime jam: %+v", jam)
	}
	must(t, game.EndJam(ended+90_000))
	if state := game.State(); state.Phase != engine.PhaseRegulationEnded || state.InOvertime {
		t.Fatalf("the bout should return to the end of regulation after the overtime jam, got %+v", state)
	}
	must(t, game.StartOvertime(ended+95_000))
}

// JamLine delta: CRG TeamJamImpl silently keeps Lead false in immediate scoring; JamLine refuses it.
func TestScorekeeperScoresTheInitialTripInOvertime(t *testing.T) {
	game := newGame(t, shortPeriodRules())
	ended := endRegulation(t, game)
	must(t, game.StartOvertime(ended))
	must(t, game.StartJam(ended+60_000))
	jam := engine.JamID{Period: 2, Number: 2}
	must(t, game.SetTripScore(jam, engine.Home, 1, engine.TripScore{BeforeStarPass: 3}))
	if err := game.SetLead(jam, engine.Away, true); !errors.Is(err, engine.ErrNoLeadInImmediateScoring) {
		t.Fatalf("lead is not awarded in overtime, got %v", err)
	}
	scorecard, _ := game.TeamJamScore(jam, engine.Home)
	if !scorecard.ImmediateScoring || scorecard.Lead || game.Score().Home != 3 {
		t.Fatalf("unexpected overtime scorecard %+v and score %+v", scorecard, game.Score())
	}
}

// Ported from CRG ScoreBoard GameImplTests.testStartOvertime_fromTimeout.
func TestScoreboardOperatorStartsOvertimeFromATimeout(t *testing.T) {
	game := newGame(t, shortPeriodRules())
	ended := endRegulation(t, game)
	must(t, game.StartOfficialTimeout(ended+2_000))
	must(t, game.StartOvertime(ended+10_000))
	state := game.State()
	if state.Phase != engine.PhaseLineup || !state.InOvertime || state.TimeoutClock.Running || state.TimeoutClock.BaseMs != 8_000 {
		t.Fatalf("overtime should end the timeout and start the lineup, got %+v", state)
	}
}

// Ported from CRG ScoreBoard GameImplTests.testStartOvertime_notLastPeriod, testStartOvertime_periodRunning, and testStartOvertime_jamRunning.
func TestScoreboardOperatorCannotStartOvertimeBeforeRegulationEnds(t *testing.T) {
	game := newGame(t, shortPeriodRules())
	must(t, game.StartJam(1_000))
	must(t, game.EndJam(70_000))
	if err := game.StartOvertime(80_000); !errors.Is(err, engine.ErrInvalidTransition) {
		t.Fatalf("overtime is only available after the last period, got %v", err)
	}
	must(t, game.StartJam(100_000))
	if err := game.StartOvertime(110_000); !errors.Is(err, engine.ErrInvalidTransition) {
		t.Fatalf("overtime is unavailable while the period clock runs, got %v", err)
	}
	if err := game.StartOvertime(165_000); !errors.Is(err, engine.ErrInvalidTransition) || game.State().InOvertime {
		t.Fatalf("overtime is unavailable during a jam, got %v", err)
	}
}

// JamLine delta: CRG _endTimeout at period end calls _possiblyEndPeriod but keeps InOvertime, and the SBO then startOvertime() for a fresh overtime lineup. WFTDA glossary (Lineup Time) allows only one lineup between consecutive jams and forbids restarting it after a timeout, so JamLine stays in overtime and starts the jam from the post-timeout window.
func TestScoreboardOperatorCallsATimeoutDuringOvertimeLineup(t *testing.T) {
	game := newGame(t, shortPeriodRules())
	ended := endRegulation(t, game)
	must(t, game.StartOvertime(ended))
	must(t, game.StartOfficialTimeout(ended+20_000))
	if state := game.State(); state.Phase != engine.PhaseOfficialTimeout || state.LineupClock.Running || state.LineupClock.BaseMs != 20_000 {
		t.Fatalf("the timeout should pause the overtime lineup, got %+v", state)
	}
	must(t, game.EndOfficialTimeout(ended+50_000))
	if state := game.State(); state.Phase != engine.PhaseRegulationEnded || state.InOvertime {
		t.Fatalf("after the timeout officials restart overtime explicitly, got %+v", state)
	}
	must(t, game.StartOvertime(ended+51_000))
	must(t, game.ClockUndo(ended+52_000))
	if state := game.State(); state.Phase != engine.PhaseRegulationEnded || state.InOvertime {
		t.Fatalf("undoing overtime should return to the end of regulation, got %+v", state)
	}
}
