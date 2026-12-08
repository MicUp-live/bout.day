package contracts

import (
	"errors"
	"testing"

	"jamline/internal/engine"
)

func TestHeadRefereeCanAddAJamInAnyPeriodOrClockState(t *testing.T) {
	game := newGame(t, shortPeriodRules())
	must(t, game.StartJam(1_000))
	must(t, game.EndJam(70_000))
	if state := game.State(); state.Phase != engine.PhaseBetweenPeriods || state.Period != 1 {
		t.Fatalf("expected the first period to be over, got %+v", state)
	}
	must(t, game.StartAdditionalJam(71_000))
	if state := game.State(); state.Phase != engine.PhaseJam || state.Period != 1 || state.Jam != 2 {
		t.Fatalf("officials can add a jam in any period, got %+v", state)
	}
}

func TestHeadRefereeAddsAJamAfterTheLastPeriodExpired(t *testing.T) {
	game := newGame(t, shortPeriodRules())
	ended := endRegulation(t, game)
	regulationEnded := game.State()
	must(t, game.StartAdditionalJam(ended+5_000))
	state := game.State()
	if state.Phase != engine.PhaseJam || state.Period != 2 || state.Jam != 2 || state.InOvertime || state.JamStartLate ||
		state.PeriodClock.Running || state.PeriodClock.BaseMs != 0 || !state.JamClock.Running || state.JamClock.MaxMs != 120_000 {
		t.Fatalf("the additional jam should run in the last period with the period clock at zero, got %+v", state)
	}
	if home := scorecard(t, game, engine.JamID{Period: 2, Number: 2}, engine.Home); home.ImmediateScoring || len(home.Trips) != 1 {
		t.Fatalf("an additional jam of the regular form has a fresh initial trip, got %+v", home)
	}
	if got := game.UndoableTransitions()[0]; got != engine.TransitionStartAdditionalJam {
		t.Fatalf("undo label = %v", got)
	}
	must(t, game.ClockUndo(ended+6_000))
	if state := game.State(); state != regulationEnded {
		t.Fatalf("undo should return to the end of regulation, got %+v", state)
	}
	if _, ok := game.TeamJamScore(engine.JamID{Period: 2, Number: 2}, engine.Home); ok {
		t.Fatal("the undone jam must not keep a scorecard")
	}
	must(t, game.StartAdditionalJam(ended+7_000))
	must(t, game.EndJam(ended+17_000))
	if state := game.State(); state.Phase != engine.PhaseRegulationEnded || state.Period != 2 || state.Jam != 2 {
		t.Fatalf("the period should close again after the jam, got %+v", state)
	}
	must(t, game.StartAdditionalJam(ended+18_000))
	if state := game.State(); state.Jam != 3 || state.Period != 2 {
		t.Fatalf("the rule does not limit the head referee to one additional jam, got %+v", state)
	}
}

func TestHeadRefereeAddsAJamAfterClosingAShortFinalPeriodWithoutWaitingTheGap(t *testing.T) {
	game := newGame(t, lastPeriodRules(140_000))
	must(t, game.StartJam(1_000))
	must(t, game.EndJam(121_000))
	must(t, game.StartOfficialTimeout(127_000))
	must(t, game.EndOfficialTimeout(128_000))
	must(t, game.EndPeriod(129_000))
	closed := game.State()
	must(t, game.StartAdditionalJam(130_000))
	state := game.State()
	if state.Phase != engine.PhaseJam || state.Period != 1 || state.Jam != 2 || state.JamStartLate || state.LineupClock.Running ||
		!state.PeriodClock.Running || state.PeriodClock.StartedAtServerMs != 130_000 || state.PeriodClock.ComputeDisplayMs(130_000) != 14_000 {
		t.Fatalf("the period clock should restart with the additional jam, got %+v", state)
	}
	must(t, game.ClockUndo(131_000))
	if state := game.State(); state != closed {
		t.Fatalf("undo should restore regulation ended, got %+v", state)
	}
	if _, ok := game.TeamJamScore(engine.JamID{Period: 1, Number: 2}, engine.Home); ok {
		t.Fatal("the undone jam must not keep a scorecard")
	}
}

func TestHeadRefereeAddsAJamWhenThePeriodClockExpiredDuringLineup(t *testing.T) {
	game := newGame(t, lastPeriodRules(141_000))
	must(t, game.StartJam(1_000))
	must(t, game.EndJam(121_000))
	must(t, game.StartAdditionalJam(150_000))
	state := game.State()
	if state.Phase != engine.PhaseJam || state.Jam != 2 || state.PeriodClock.Running || state.PeriodClock.BaseMs != 0 ||
		state.LineupClock.Running || state.LineupClock.BaseMs != 21_000 {
		t.Fatalf("the period should end at its expiry and the jam still start, got %+v", state)
	}
}

func TestHeadRefereeAddsAnOvertimeJamAfterAnOvertimeJam(t *testing.T) {
	game := newGame(t, shortPeriodRules())
	ended := endRegulation(t, game)
	must(t, game.StartOvertime(ended))
	otJam := engine.JamID{Period: 2, Number: 2}
	must(t, game.StartJam(ended+60_000))
	must(t, game.SetTripScore(otJam, engine.Home, 1, engine.TripScore{BeforeStarPass: 3}))
	must(t, game.EndJam(ended+80_000))
	regulationEnded := game.State()
	if game.Score().Home == game.Score().Away {
		t.Fatal("the score should not be tied")
	}
	must(t, game.StartAdditionalJam(ended+90_000))
	lineup := game.State()
	if lineup.Phase != engine.PhaseLineup || !lineup.InOvertime || lineup.Period != 2 || lineup.Jam != 2 || lineup.PeriodClock.Running ||
		lineup.PeriodClock.BaseMs != 0 || !lineup.LineupClock.Running || lineup.LineupClock.MaxMs != 60_000 {
		t.Fatalf("the additional jam should begin with the overtime lineup, got %+v", lineup)
	}
	must(t, game.StartJam(ended+150_000))
	jam := game.State()
	if jam.Phase != engine.PhaseJam || jam.Jam != 3 || !jam.InOvertime || jam.PeriodClock.Running || jam.JamClock.MaxMs != 120_000 {
		t.Fatalf("the jam after the lineup should be overtime, got %+v", jam)
	}
	if home := scorecard(t, game, engine.JamID{Period: 2, Number: 3}, engine.Home); !home.ImmediateScoring {
		t.Fatalf("an overtime jam scores from the initial trip, got %+v", home)
	}
	must(t, game.ClockUndo(ended+151_000))
	must(t, game.ClockUndo(ended+151_000))
	if state := game.State(); state != regulationEnded {
		t.Fatalf("undoing both should return to the end of regulation, got %+v", state)
	}
	if _, ok := game.TeamJamScore(engine.JamID{Period: 2, Number: 3}, engine.Home); ok {
		t.Fatal("the undone jam must not keep a scorecard")
	}
}

func TestHeadRefereeCannotAddAJamDuringAJamOrBeforeStart(t *testing.T) {
	scheduled := newGame(t, lastPeriodRules(60_000))
	refusesAdditionalJam(t, scheduled, 1_000)

	running := newGame(t, lastPeriodRules(60_000))
	must(t, running.StartJam(1_000))
	refusesAdditionalJam(t, running, 40_000)

	if err := running.StartAdditionalJam(500); !errors.Is(err, engine.ErrStaleTransition) {
		t.Fatalf("a stale command should be refused, got %v", err)
	}
}
