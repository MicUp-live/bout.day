package contracts

import (
	"testing"

	"jamline/internal/engine"
)

func TestHeadRefereeCanAddAJamInAnyPeriodOrClockState(t *testing.T) {
	bout := newBout(t, shortPeriodRules())
	bout.StartJam(1_000)
	bout.EndJam(70_000)
	if state := bout.State(); state.Phase != engine.PhaseBetweenPeriods || state.Period != 1 {
		t.Fatalf("expected the first period to be over, got %+v", state)
	}
	bout.StartAdditionalJam(71_000)
	if state := bout.State(); state.Phase != engine.PhaseJam || state.Period != 1 || state.Jam != 2 {
		t.Fatalf("officials can add a jam in any period, got %+v", state)
	}
}

func TestHeadRefereeAddsAJamAfterTheLastPeriodExpired(t *testing.T) {
	bout := newBout(t, shortPeriodRules())
	ended := bout.EndRegulation()
	regulationEnded := bout.State()
	bout.StartAdditionalJam(ended + 5_000)
	state := bout.State()
	if state.Phase != engine.PhaseJam || state.Period != 2 || state.Jam != 2 || state.InOvertime || state.JamStartLate ||
		state.PeriodClock.Running || state.PeriodClock.BaseMs != 0 || !state.JamClock.Running || state.JamClock.MaxMs != 120_000 {
		t.Fatalf("the additional jam should run in the last period with the period clock at zero, got %+v", state)
	}
	if home := bout.Jam(2, 2).Home().Scorecard(); home.ImmediateScoring || len(home.Trips) != 1 {
		t.Fatalf("an additional jam of the regular form has a fresh initial trip, got %+v", home)
	}
	if got := bout.UndoableTransitions()[0]; got != engine.TransitionStartAdditionalJam {
		t.Fatalf("undo label = %v", got)
	}
	bout.ClockUndo(ended + 6_000)
	if state := bout.State(); state != regulationEnded {
		t.Fatalf("undo should return to the end of regulation, got %+v", state)
	}
	if _, ok := bout.Jam(2, 2).Home().LookupScorecard(); ok {
		t.Fatal("the undone jam must not keep a scorecard")
	}
	bout.StartAdditionalJam(ended + 7_000)
	bout.EndJam(ended + 17_000)
	if state := bout.State(); state.Phase != engine.PhaseRegulationEnded || state.Period != 2 || state.Jam != 2 {
		t.Fatalf("the period should close again after the jam, got %+v", state)
	}
	bout.StartAdditionalJam(ended + 18_000)
	if state := bout.State(); state.Jam != 3 || state.Period != 2 {
		t.Fatalf("the rule does not limit the head referee to one additional jam, got %+v", state)
	}
}

func TestHeadRefereeAddsAJamAfterClosingAShortFinalPeriodWithoutWaitingTheGap(t *testing.T) {
	bout := newBout(t, lastPeriodRules(140_000))
	bout.StartJam(1_000)
	bout.EndJam(121_000)
	bout.StartOfficialTimeout(127_000)
	bout.EndOfficialTimeout(128_000)
	bout.EndPeriod(129_000)
	closed := bout.State()
	bout.StartAdditionalJam(130_000)
	state := bout.State()
	if state.Phase != engine.PhaseJam || state.Period != 1 || state.Jam != 2 || state.JamStartLate || state.LineupClock.Running ||
		!state.PeriodClock.Running || state.PeriodClock.StartedAtServerMs != 130_000 || state.PeriodClock.ComputeDisplayMs(130_000) != 14_000 {
		t.Fatalf("the period clock should restart with the additional jam, got %+v", state)
	}
	bout.ClockUndo(131_000)
	if state := bout.State(); state != closed {
		t.Fatalf("undo should restore regulation ended, got %+v", state)
	}
	if _, ok := bout.Jam(1, 2).Home().LookupScorecard(); ok {
		t.Fatal("the undone jam must not keep a scorecard")
	}
}

func TestHeadRefereeAddsAJamWhenThePeriodClockExpiredDuringLineup(t *testing.T) {
	bout := newBout(t, lastPeriodRules(141_000))
	bout.StartJam(1_000)
	bout.EndJam(121_000)
	bout.StartAdditionalJam(150_000)
	state := bout.State()
	if state.Phase != engine.PhaseJam || state.Jam != 2 || state.PeriodClock.Running || state.PeriodClock.BaseMs != 0 ||
		state.LineupClock.Running || state.LineupClock.BaseMs != 21_000 {
		t.Fatalf("the period should end at its expiry and the jam still start, got %+v", state)
	}
}

func TestHeadRefereeAddsAnOvertimeJamAfterAnOvertimeJam(t *testing.T) {
	bout := newBout(t, shortPeriodRules())
	ended := bout.EndRegulation()
	bout.StartOvertime(ended)
	otJam := bout.Jam(2, 2)
	bout.StartJam(ended + 60_000)
	otJam.Home().Trip(1).Scores(3)
	bout.EndJam(ended + 80_000)
	regulationEnded := bout.State()
	if bout.Score().Home == bout.Score().Away {
		t.Fatal("the score should not be tied")
	}
	bout.StartAdditionalJam(ended + 90_000)
	lineup := bout.State()
	if lineup.Phase != engine.PhaseLineup || !lineup.InOvertime || lineup.Period != 2 || lineup.Jam != 2 || lineup.PeriodClock.Running ||
		lineup.PeriodClock.BaseMs != 0 || !lineup.LineupClock.Running || lineup.LineupClock.MaxMs != 60_000 {
		t.Fatalf("the additional jam should begin with the overtime lineup, got %+v", lineup)
	}
	bout.StartJam(ended + 150_000)
	jam := bout.State()
	if jam.Phase != engine.PhaseJam || jam.Jam != 3 || !jam.InOvertime || jam.PeriodClock.Running || jam.JamClock.MaxMs != 120_000 {
		t.Fatalf("the jam after the lineup should be overtime, got %+v", jam)
	}
	if home := bout.Jam(2, 3).Home().Scorecard(); !home.ImmediateScoring {
		t.Fatalf("an overtime jam scores from the initial trip, got %+v", home)
	}
	bout.ClockUndo(ended + 151_000)
	bout.Again("a second undo also takes back the additional jam", func() { bout.ClockUndo(ended + 151_000) })
	if state := bout.State(); state != regulationEnded {
		t.Fatalf("undoing both should return to the end of regulation, got %+v", state)
	}
	if _, ok := bout.Jam(2, 3).Home().LookupScorecard(); ok {
		t.Fatal("the undone jam must not keep a scorecard")
	}
}

func TestHeadRefereeCannotAddAJamDuringAJamOrBeforeStart(t *testing.T) {
	scheduled := newBout(t, lastPeriodRules(60_000))
	scheduled.RefusesWithoutTrace(engine.ErrInvalidTransition, "no additional jam before the bout starts", func() { scheduled.StartAdditionalJam(1_000) })

	running := newBout(t, lastPeriodRules(60_000))
	running.StartJam(1_000)
	running.RefusesWithoutTrace(engine.ErrInvalidTransition, "no additional jam while a jam is running", func() { running.StartAdditionalJam(40_000) })

	running.Refuses(engine.ErrStaleTransition, "a stale command should be refused", func() { running.StartAdditionalJam(500) })
}
