package contracts

import (
	"errors"
	"testing"

	"jamline/internal/engine"
)

// Ported from CRG ScoreBoard GameImplTests.testTimeout_fromLineup and testTimeout_fromJam. JamLine delta: CRG ends a running jam when a timeout is called; WFTDA 1.3 allows timeouts only between jams, so officials end the jam first.
func TestOfficialsCallATimeoutOnlyBetweenJams(t *testing.T) {
	game := newGame(t, engine.StandardFlatTrackRules())
	must(t, game.StartJam(1_000))
	jam := game.State()
	if err := game.StartOfficialTimeout(5_000); !errors.Is(err, engine.ErrInvalidTransition) || game.State() != jam {
		t.Fatalf("a timeout cannot be called during a jam, got %v and %+v", err, game.State())
	}
	must(t, game.EndJam(11_000))
	must(t, game.StartOfficialTimeout(20_000))
	state := game.State()
	if state.Phase != engine.PhaseOfficialTimeout || state.PeriodClock.Running || state.PeriodClock.BaseMs != 1_781_000 ||
		state.JamClock.Running || state.LineupClock.Running || state.LineupClock.BaseMs != 9_000 ||
		!state.TimeoutClock.Running || state.TimeoutClock.ComputeDisplayMs(20_000) != 0 {
		t.Fatalf("the timeout should stop the period and lineup clocks and start the timeout clock, got %+v", state)
	}
	if got := game.UndoableTransitions()[0]; got != engine.TransitionStartTimeout {
		t.Fatalf("undo label = %v", got)
	}
}

// Ported from CRG ScoreBoard GameImplTests.testStopJam_endTimeoutDuringPeriod, testStartJam_fromLineupAfterTimeout, and testStartJam_fromTimeout.
func TestScoreboardOperatorEndsTheTimeoutBeforeTheNextJam(t *testing.T) {
	game := newGame(t, engine.StandardFlatTrackRules())
	must(t, game.StartJam(1_000))
	must(t, game.EndJam(11_000))
	must(t, game.StartOfficialTimeout(15_000))
	must(t, game.EndOfficialTimeout(60_000))
	waiting := game.State()
	if waiting.Phase != engine.PhaseAfterTimeout || waiting.PeriodClock.Running || waiting.PeriodClock.BaseMs != 1_786_000 ||
		waiting.LineupClock.Running || waiting.TimeoutClock.Running || waiting.TimeoutClock.BaseMs != 45_000 {
		t.Fatalf("the period clock should stay stopped until the next jam, got %+v", waiting)
	}
	must(t, game.StartJam(61_000))
	if state := game.State(); state.Phase != engine.PhaseJam || state.Period != 1 || state.Jam != 2 || state.JamStartLate ||
		!state.PeriodClock.Running || state.PeriodClock.StartedAtServerMs != 61_000 || state.PeriodClock.BaseMs != 1_786_000 ||
		state.TimeoutClock.Running || state.LineupClock.Running {
		t.Fatalf("the jam-starting whistle should restart the period clock, got %+v", state)
	}
}

// Ported from CRG ScoreBoard GameImplTests.testStopJam_endTimeoutAfterPeriod.
func TestEndingATimeoutWithThePeriodClockAtZeroEndsThePeriod(t *testing.T) {
	game := newGame(t, engine.StandardFlatTrackRules())
	must(t, game.StartJam(1_000))
	must(t, game.EndJam(11_000))
	must(t, game.StartOfficialTimeout(15_000))
	must(t, game.SetPeriodClock(16_000, 0))
	must(t, game.EndOfficialTimeout(20_000))
	if state := game.State(); state.Phase != engine.PhaseBetweenPeriods || state.Period != 1 || state.PeriodClock.Running ||
		state.PeriodClock.BaseMs != 0 || state.LineupClock.Running || state.TimeoutClock.Running {
		t.Fatalf("the period should end with the timeout, got %+v", state)
	}
	must(t, game.StartJam(41_000))
	if state := game.State(); state.Period != 2 || state.Jam != 1 {
		t.Fatalf("the next jam should open the second period, got %+v", state)
	}
}

// Ported from CRG ScoreBoard GameImplTests.testTimeout_fromIntermission. JamLine has no intermission clock, so the timeout neither extends nor advances the period; it ends back between periods.
func TestOfficialsCallATimeoutBetweenPeriods(t *testing.T) {
	game := newGame(t, shortPeriodRules())
	must(t, game.StartJam(1_000))
	must(t, game.EndJam(65_000))
	must(t, game.StartOfficialTimeout(70_000))
	if state := game.State(); state.Phase != engine.PhaseOfficialTimeout || state.Period != 1 || state.PeriodClock.Running ||
		state.PeriodClock.BaseMs != 0 || state.LineupClock.Running || !state.TimeoutClock.Running || state.TimeoutClock.StartedAtServerMs != 70_000 {
		t.Fatalf("unexpected timeout between periods: %+v", state)
	}
	must(t, game.EndOfficialTimeout(100_000))
	if state := game.State(); state.Phase != engine.PhaseBetweenPeriods || state.Period != 1 || state.TimeoutClock.Running {
		t.Fatalf("the timeout should end between periods, got %+v", state)
	}
	must(t, game.StartJam(101_000))
	if state := game.State(); state.Period != 2 || state.Jam != 1 || state.PeriodClock.ComputeDisplayMs(101_000) != 60_000 {
		t.Fatalf("the next jam should open the second period, got %+v", state)
	}
}

// Ported from CRG ScoreBoard GameImplTests.testTimeoutBeforeFirstJam: officials may call a timeout before Jam 1, and ending a nonexistent timeout is still refused.
func TestOfficialsCanCallATimeoutBeforeTheFirstJam(t *testing.T) {
	game := newGame(t, engine.StandardFlatTrackRules())
	scheduled := game.State()
	if err := game.EndOfficialTimeout(500); !errors.Is(err, engine.ErrInvalidTransition) || game.State() != scheduled {
		t.Fatalf("there is no timeout to end yet, got %v and %+v", err, game.State())
	}
	must(t, game.StartOfficialTimeout(1_000))
	if state := game.State(); state.Phase != engine.PhaseOfficialTimeout || !state.TimeoutClock.Running {
		t.Fatalf("official timeout before Jam 1 should be allowed, got %+v", state)
	}
}
