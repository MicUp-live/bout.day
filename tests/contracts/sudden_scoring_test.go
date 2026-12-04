package contracts

import (
	"testing"

	"jamline/internal/engine"
)

// Ported from CRG ScoreBoard GameImplTests.testStartJam_suddenScoring. That test sets IN_SUDDEN_SCORING directly; CRG GameImpl._preparePeriod derives it from the same thresholds at period start, so a zero point difference enters sudden scoring at 0-0 there too.
func TestScoreboardOperatorStartsAShortenedSuddenScoringJam(t *testing.T) {
	rules := engine.StandardFlatTrackRules()
	rules.SuddenScoring = true
	rules.SuddenScoringMinPointsDifference = 0
	game := newGame(t, rules)
	must(t, game.StartJam(1_000))
	state := game.State()
	if !state.InSuddenScoring || !state.JamClock.Running || state.JamClock.MaxMs != 60_000 {
		t.Fatalf("unexpected sudden scoring jam: %+v", state)
	}
	jam := engine.JamID{Period: 1, Number: 1}
	must(t, game.SetTripScore(jam, engine.Away, 1, engine.TripScore{BeforeStarPass: 2}))
	if game.Score().Away != 2 {
		t.Fatalf("the initial trip should score under sudden scoring, got %+v", game.Score())
	}
}

func suddenScoringHalftime(t *testing.T, homePoints, awayPoints int) *engine.Game {
	t.Helper()
	rules := shortPeriodRules()
	rules.SuddenScoring = true
	rules.MaxPointsPerTrip = 200
	game := newGame(t, rules)
	jam := engine.JamID{Period: 1, Number: 1}
	must(t, game.StartJam(1_000))
	recordScoringTrip(t, game, jam, engine.Home, homePoints)
	recordScoringTrip(t, game, jam, engine.Away, awayPoints)
	must(t, game.EndJam(70_000))
	must(t, game.StartJam(100_000))
	return game
}

func TestScoreboardOperatorEntersSuddenScoringFromTheHalftimeScore(t *testing.T) {
	game := suddenScoringHalftime(t, 160, 10)
	state := game.State()
	if state.Period != 2 || !state.InSuddenScoring || state.JamClock.MaxMs != 60_000 {
		t.Fatalf("a 150-point gap with the trailing team at 25 or fewer should trigger sudden scoring, got %+v", state)
	}
	scorecard, _ := game.TeamJamScore(engine.JamID{Period: 2, Number: 1}, engine.Away)
	if !scorecard.ImmediateScoring {
		t.Fatalf("sudden scoring jams have no initial trip, got %+v", scorecard)
	}
}

func TestScoreboardOperatorStaysInRegularPlayWhenTheTrailingTeamHasScored(t *testing.T) {
	game := suddenScoringHalftime(t, 200, 30)
	if state := game.State(); state.InSuddenScoring || state.JamClock.MaxMs != 120_000 {
		t.Fatalf("a trailing team above 25 points should keep regular jams, got %+v", state)
	}
}

// Mirrors CRG ScoreBoard ClockImpl: overtime jams use the regular jam duration even under sudden scoring.
func TestScoreboardOperatorRunsAFullOvertimeJamDuringSuddenScoring(t *testing.T) {
	rules := shortPeriodRules()
	rules.SuddenScoring = true
	rules.SuddenScoringMinPointsDifference = 0
	game := newGame(t, rules)
	ended := endRegulation(t, game)
	must(t, game.StartOvertime(ended))
	must(t, game.StartJam(ended+60_000))
	if state := game.State(); !state.InSuddenScoring || !state.InOvertime || state.JamClock.MaxMs != 120_000 {
		t.Fatalf("unexpected overtime jam under sudden scoring: %+v", state)
	}
}
