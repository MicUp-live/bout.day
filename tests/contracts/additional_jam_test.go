package contracts

import (
	"errors"
	"slices"
	"testing"

	"jamline/internal/engine"
)

func lastPeriodRules(periodMs int64) engine.Ruleset {
	rules := engine.StandardFlatTrackRules()
	rules.Periods = 1
	rules.PeriodDurationMs = periodMs
	return rules
}

func refusesAdditionalJam(t *testing.T, game *engine.Game, nowMs int64) {
	t.Helper()
	before, undo := game.State(), game.UndoableTransitions()
	if err := game.StartAdditionalJam(nowMs); !errors.Is(err, engine.ErrInvalidTransition) || game.State() != before || !slices.Equal(game.UndoableTransitions(), undo) {
		t.Fatalf("the additional jam should be refused without a trace, got %v and %+v", err, game.State())
	}
}

// JamLine delta: CRG testStartJam_earlyInIntermission starts a jam early in any intermission as an extension of the ended period. WFTDA 1.1 Additional Jams only applies at the end of the game, so JamLine refuses it in an earlier period and StartJam keeps opening the next one.
func TestHeadRefereeCannotAddAJamToTheFirstPeriod(t *testing.T) {
	game := newGame(t, shortPeriodRules())
	must(t, game.StartJam(1_000))
	must(t, game.EndJam(70_000))
	if state := game.State(); state.Phase != engine.PhaseBetweenPeriods || state.Period != 1 {
		t.Fatalf("expected the first period to be over, got %+v", state)
	}
	refusesAdditionalJam(t, game, 71_000)
}

func TestHeadRefereeCannotAddAJamWhileThePeriodClockHas30SecondsOrMore(t *testing.T) {
	game := newGame(t, lastPeriodRules(150_000))
	must(t, game.StartJam(1_000))
	must(t, game.EndJam(121_000))
	if state := game.State(); state.Phase != engine.PhaseLineup || state.PeriodClock.ComputeDisplayMs(121_000) != 30_000 {
		t.Fatalf("expected exactly 30 seconds left, got %+v", state)
	}
	refusesAdditionalJam(t, game, 121_000)
	must(t, game.StartAdditionalJam(121_001))
	if state := game.State(); state.Phase != engine.PhaseJam || state.Jam != 2 {
		t.Fatalf("one millisecond under 30 seconds should allow it, got %+v", state)
	}

	early := newGame(t, lastPeriodRules(300_000))
	must(t, early.StartJam(1_000))
	must(t, early.EndJam(11_000))
	refusesAdditionalJam(t, early, 20_000)
}

func TestHeadRefereeAddsAJamAfterTheLastPeriodExpired(t *testing.T) {
	game := newGame(t, shortPeriodRules())
	ended := endRegulation(t, game)
	regulationEnded := game.State()
	if err := game.StartJam(ended + 5_000); !errors.Is(err, engine.ErrInvalidTransition) || game.State() != regulationEnded {
		t.Fatalf("a normal start cannot continue a finished game, got %v and %+v", err, game.State())
	}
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

func TestHeadRefereeAddsAJamDuringTheLastLineupWithoutWaitingTheGap(t *testing.T) {
	game := newGame(t, lastPeriodRules(140_000))
	must(t, game.StartJam(1_000))
	must(t, game.EndJam(121_000))
	lineup := game.State()
	if err := game.StartJam(126_000); !errors.Is(err, engine.ErrLineupInProgress) || game.State() != lineup {
		t.Fatalf("a normal start must wait for the gap, got %v and %+v", err, game.State())
	}
	must(t, game.StartAdditionalJam(126_000))
	state := game.State()
	if state.Phase != engine.PhaseJam || state.Period != 1 || state.Jam != 2 || state.JamStartLate || state.LineupClock.Running ||
		!state.PeriodClock.Running || state.PeriodClock.StartedAtServerMs != 1_000 || state.PeriodClock.ComputeDisplayMs(126_000) != 15_000 {
		t.Fatalf("the period clock should keep running through the additional jam, got %+v", state)
	}
	must(t, game.ClockUndo(127_000))
	if state := game.State(); state != lineup {
		t.Fatalf("undo should restore the lineup, got %+v", state)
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

func TestHeadRefereeAddsAJamAfterATimeoutAtTheEndOfTheGame(t *testing.T) {
	game := newGame(t, lastPeriodRules(141_000))
	must(t, game.StartJam(1_000))
	must(t, game.EndJam(121_000))
	must(t, game.StartOfficialTimeout(122_000))
	refusesAdditionalJam(t, game, 123_000)
	must(t, game.EndOfficialTimeout(150_000))
	must(t, game.StartAdditionalJam(150_500))
	state := game.State()
	if state.Phase != engine.PhaseJam || state.Period != 1 || state.Jam != 2 || state.JamStartLate ||
		!state.PeriodClock.Running || state.PeriodClock.StartedAtServerMs != 150_500 || state.PeriodClock.ComputeDisplayMs(150_500) != 20_000 {
		t.Fatalf("the period clock should restart with the jam, got %+v", state)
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
	refusesAdditionalJam(t, game, ended+95_000)
	if err := game.StartJam(ended + 149_999); !errors.Is(err, engine.ErrLineupInProgress) || game.State() != lineup {
		t.Fatalf("the overtime lineup must run its full length, got %v and %+v", err, game.State())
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

func TestHeadRefereeCannotAddAJamDuringAJamOrTimeoutOrPendingContinuation(t *testing.T) {
	running := newGame(t, lastPeriodRules(60_000))
	must(t, running.StartJam(1_000))
	refusesAdditionalJam(t, running, 40_000)

	timeout := newGame(t, shortPeriodRules())
	ended := endRegulation(t, timeout)
	must(t, timeout.StartOfficialTimeout(ended+2_000))
	refusesAdditionalJam(t, timeout, ended+3_000)

	rules := injuryRules()
	rules.Periods = 1
	rules.PeriodDurationMs = 60_000
	continuation := newGame(t, rules)
	must(t, continuation.StartJam(1_000))
	must(t, continuation.EndJam(65_000))
	must(t, continuation.SetInjuryContinuationUpcoming(66_000, true))
	refusesAdditionalJam(t, continuation, 70_000)

	if err := running.StartAdditionalJam(500); !errors.Is(err, engine.ErrStaleTransition) {
		t.Fatalf("a stale command should be refused, got %v", err)
	}
}
