package contracts

import (
	"errors"
	"testing"

	"jamline/internal/engine"
)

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

// JamLine delta: CRG _endTimeout at period end calls _possiblyEndPeriod, which starts intermission but keeps InOvertime; the SBO then either calls startOvertime() for a fresh overtime lineup or starts a jam from intermission, which still runs as an overtime jam in period 2. WFTDA glossary (Lineup Time) allows only one lineup between consecutive jams and forbids restarting it after a timeout, so JamLine stays in overtime and starts the jam from the post-timeout window.
func TestScoreboardOperatorCallsATimeoutDuringOvertimeLineup(t *testing.T) {
	game := newGame(t, shortPeriodRules())
	ended := endRegulation(t, game)
	must(t, game.StartOvertime(ended))
	must(t, game.StartOfficialTimeout(ended+20_000))
	if state := game.State(); state.Phase != engine.PhaseOfficialTimeout || !state.InOvertime || state.LineupClock.Running ||
		state.LineupClock.BaseMs != 20_000 || state.PeriodClock.Running || state.PeriodClock.BaseMs != 0 {
		t.Fatalf("the timeout should pause the overtime lineup without closing the period, got %+v", state)
	}
	timeout := game.State()
	if err := game.SetPeriodClock(ended+30_000, 10_000); !errors.Is(err, engine.ErrInvalidTransition) || game.State() != timeout {
		t.Fatalf("the period clock stays at zero during overtime, got %v %+v", err, game.State())
	}
	must(t, game.EndOfficialTimeout(ended+50_000))
	if state := game.State(); state.Phase != engine.PhaseAfterTimeout || !state.InOvertime || state.Period != 2 ||
		state.PeriodClock.Running || state.PeriodClock.BaseMs != 0 || state.TimeoutClock.Running {
		t.Fatalf("ending the timeout should leave overtime open, got %+v", state)
	}
	if err := game.StartOvertime(ended + 51_000); !errors.Is(err, engine.ErrInvalidTransition) {
		t.Fatalf("overtime is already in progress, got %v", err)
	}
	if err := game.EndPeriod(ended + 51_000); !errors.Is(err, engine.ErrInvalidTransition) {
		t.Fatalf("officials cannot close the period during overtime, got %v", err)
	}
	must(t, game.ClockUndo(ended+51_000))
	if state := game.State(); state.Phase != engine.PhaseOfficialTimeout || !state.InOvertime || !state.TimeoutClock.Running {
		t.Fatalf("undo should restore the overtime timeout, got %+v", state)
	}
	must(t, game.EndOfficialTimeout(ended+52_000))
	must(t, game.StartJam(ended+60_000))
	jam := game.State()
	scorecard, _ := game.TeamJamScore(engine.JamID{Period: 2, Number: 2}, engine.Home)
	if jam.Phase != engine.PhaseJam || jam.Period != 2 || jam.Jam != 2 || !jam.InOvertime || jam.JamStartLate ||
		jam.JamClock.MaxMs != 120_000 || jam.PeriodClock.Running || jam.PeriodClock.BaseMs != 0 || !scorecard.ImmediateScoring {
		t.Fatalf("the next jam should be overtime after the timeout, got %+v %+v", jam, scorecard)
	}
	if err := game.SetLead(engine.JamID{Period: 2, Number: 2}, engine.Home, true); !errors.Is(err, engine.ErrNoLeadInImmediateScoring) {
		t.Fatalf("the overtime jam should not award lead, got %v", err)
	}
	must(t, game.ClockUndo(ended+61_000))
	must(t, game.StartJam(ended+82_001))
	if state := game.State(); !state.InOvertime || !state.JamStartLate {
		t.Fatalf("starting more than 30s after the timeout should be late, got %+v", state)
	}
}

func TestStartOvertimeRequiresTiedScoreAndNoPendingContinuation(t *testing.T) {
	untied := newGame(t, shortPeriodRules())
	must(t, untied.StartJam(1_000))
	must(t, untied.EndJam(70_000))
	must(t, untied.StartJam(100_000))
	recordScoringTrip(t, untied, engine.JamID{Period: 2, Number: 1}, engine.Home, 4)
	must(t, untied.EndJam(170_000))
	refuses(t, untied, engine.ErrInvalidTransition, func() error { return untied.StartOvertime(171_000) })

	rules := injuryRules()
	rules.PeriodDurationMs = 60_000
	cont := newGame(t, rules)
	must(t, cont.StartJam(1_000))
	must(t, cont.EndJam(70_000))
	must(t, cont.StartJam(100_000))
	must(t, cont.EndJam(120_000))
	must(t, cont.StartOfficialTimeout(121_000))
	must(t, cont.SetPeriodClock(122_000, 0))
	must(t, cont.SetInjuryContinuationUpcoming(123_000, true))
	must(t, cont.EndOfficialTimeout(130_000))
	refuses(t, cont, engine.ErrInvalidTransition, func() error { return cont.StartOvertime(131_000) })
}

func TestStartOvertimeAllowedWhenTiedFinalPeriodEndedEarly(t *testing.T) {
	game := newGame(t, shortPeriodRules())
	must(t, game.StartJam(1_000))
	must(t, game.EndJam(70_000))
	must(t, game.StartJam(100_000))
	// End Jam 2 after 41s of a 60s period so 19s remain (<30s lineup -> officials may end the period after an OTO).
	must(t, game.EndJam(141_000))
	must(t, game.StartOfficialTimeout(141_000))
	must(t, game.EndOfficialTimeout(142_000))
	must(t, game.EndPeriod(143_000))
	must(t, game.StartOvertime(144_000))
	if state := game.State(); !state.InOvertime || state.PeriodClock.ComputeDisplayMs(144_000) != 19_000 {
		t.Fatalf("expected overtime to start and preserve 19s stopped period clock, got %+v", state)
	}
}
