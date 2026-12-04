package contracts

import (
	"errors"
	"testing"

	"jamline/internal/engine"
)

func TestOfficialsCorrectThePreviousJamAcrossPeriods(t *testing.T) {
	rules := engine.StandardFlatTrackRules()
	rules.PeriodDurationMs = 240_000
	game := newGame(t, rules)
	if err := game.StartJam(1_000); err != nil {
		t.Fatal(err)
	}
	first := engine.JamID{Period: 1, Number: 1}
	recordScoringTrip(t, game, first, engine.Home, 1)
	if err := game.EndJam(110_000); err != nil {
		t.Fatal(err)
	}
	if err := game.StartJam(140_000); err != nil {
		t.Fatal(err)
	}
	lastOfPeriod := engine.JamID{Period: 1, Number: 2}
	recordScoringTrip(t, game, lastOfPeriod, engine.Home, 2)
	if err := game.CorrectTripScore(141_000, first, engine.Home, 2, engine.TripScore{BeforeStarPass: 2}); err != nil {
		t.Fatalf("the late-game cutoff should not apply in the first period: %v", err)
	}
	if err := game.EndJam(245_000); err != nil {
		t.Fatal(err)
	}
	if err := game.StartJam(275_000); err != nil {
		t.Fatal(err)
	}
	firstOfNextPeriod := engine.JamID{Period: 2, Number: 1}
	recordScoringTrip(t, game, firstOfNextPeriod, engine.Away, 1)
	clocks := game.State()
	if err := game.CorrectTripScore(276_000, first, engine.Home, 2, engine.TripScore{BeforeStarPass: 4}); !errors.Is(err, engine.ErrScoreCorrectionClosed) {
		t.Fatalf("a jam more than one behind should stay closed, got %v", err)
	}
	for range 2 {
		if err := game.CorrectTripScore(276_000, lastOfPeriod, engine.Home, 2, engine.TripScore{BeforeStarPass: 1}); err != nil {
			t.Fatal(err)
		}
	}
	if score := game.Score(); score != (engine.BoutScore{Home: 3, Away: 1}) {
		t.Fatalf("the correction should apply once to the previous period, got %+v", score)
	}
	for _, want := range []struct {
		jam    engine.JamID
		team   engine.TeamSide
		points int
	}{
		{jam: first, team: engine.Home, points: 2},
		{jam: lastOfPeriod, team: engine.Home, points: 1},
		{jam: firstOfNextPeriod, team: engine.Away, points: 1},
	} {
		scorecard, ok := game.TeamJamScore(want.jam, want.team)
		if !ok || len(scorecard.Trips) != 2 || scorecard.Trips[1] != (engine.TripScore{BeforeStarPass: want.points}) {
			t.Fatalf("jam %+v should retain its own trip score, got %+v", want.jam, scorecard)
		}
	}
	if game.State() != clocks {
		t.Fatal("score corrections should leave the clock state intact")
	}
	if err := game.EndJam(300_000); err != nil {
		t.Fatal(err)
	}
	if err := game.CorrectTripScore(300_000, lastOfPeriod, engine.Home, 2, engine.TripScore{BeforeStarPass: 3}); !errors.Is(err, engine.ErrScoreCorrectionClosed) {
		t.Fatalf("the following jam has ended, got %v", err)
	}
}

func TestOfficialsCorrectErrorsBeforeTheLateGameCutoff(t *testing.T) {
	rules := engine.StandardFlatTrackRules()
	rules.Periods = 1
	rules.PeriodDurationMs = 240_000
	game := newGame(t, rules)
	jam := engine.JamID{Period: 1, Number: 1}
	if err := game.StartJam(1_000); err != nil {
		t.Fatal(err)
	}
	recordScoringTrip(t, game, jam, engine.Home, 1)
	if err := game.EndJam(60_000); err != nil {
		t.Fatal(err)
	}
	if err := game.StartJam(120_000); err != nil {
		t.Fatal(err)
	}
	current := engine.JamID{Period: 1, Number: 2}
	recordScoringTrip(t, game, current, engine.Away, 1)
	if err := game.CorrectTripScore(119_000, jam, engine.Home, 2, engine.TripScore{BeforeStarPass: 4}); !errors.Is(err, engine.ErrStaleTransition) {
		t.Fatalf("the correction should use current server time, got %v", err)
	}
	if err := game.CorrectTripScore(121_000, jam, engine.Home, 2, engine.TripScore{BeforeStarPass: 2}); err != nil {
		t.Fatalf("at exactly two minutes, the correction window is still open: %v", err)
	}
	if err := game.CorrectTripScore(121_001, jam, engine.Home, 2, engine.TripScore{BeforeStarPass: 3}); !errors.Is(err, engine.ErrScoreCorrectionClosed) {
		t.Fatalf("with less than two minutes left, the previous jam should be locked, got %v", err)
	}
	if score := game.Score(); score.Home != 2 {
		t.Fatalf("rejected corrections must leave the score intact, got %+v", score)
	}
	if err := game.EndJam(130_000); err != nil {
		t.Fatal(err)
	}
	if err := game.CorrectTripScore(130_000, current, engine.Away, 2, engine.TripScore{BeforeStarPass: 2}); err != nil {
		t.Fatalf("the just-ended jam remains correctable until the next whistle: %v", err)
	}
	if err := game.StartJam(160_000); err != nil {
		t.Fatal(err)
	}
	if err := game.CorrectTripScore(160_000, current, engine.Away, 2, engine.TripScore{BeforeStarPass: 3}); !errors.Is(err, engine.ErrScoreCorrectionClosed) {
		t.Fatalf("the next whistle should close the previous jam in late regulation, got %v", err)
	}
	if score := game.Score(); score != (engine.BoutScore{Home: 2, Away: 2}) {
		t.Fatalf("the scoreboard should retain only corrections made inside the window, got %+v", score)
	}
}

func TestOfficialsCannotCorrectThePreviousJamAfterTheFollowingJamClockExpires(t *testing.T) {
	game := newGame(t, engine.StandardFlatTrackRules())
	jam := engine.JamID{Period: 1, Number: 1}
	if err := game.StartJam(1_000); err != nil {
		t.Fatal(err)
	}
	recordScoringTrip(t, game, jam, engine.Away, 1)
	if err := game.EndJam(10_000); err != nil {
		t.Fatal(err)
	}
	if err := game.StartJam(40_000); err != nil {
		t.Fatal(err)
	}
	if err := game.CorrectTripScore(159_999, jam, engine.Away, 2, engine.TripScore{BeforeStarPass: 2}); err != nil {
		t.Fatal(err)
	}
	if err := game.CorrectTripScore(160_000, jam, engine.Away, 2, engine.TripScore{BeforeStarPass: 3}); !errors.Is(err, engine.ErrScoreCorrectionClosed) {
		t.Fatalf("a late end command should not extend the correction window, got %v", err)
	}
	if score := game.Score(); score.Away != 2 {
		t.Fatalf("the scoreboard should retain the last accepted correction, got %+v", score)
	}
}

// Ported from CRG ScoreBoard TeamJamImplTests.testLateScoreChange. JamLine delta: under its WFTDA late-score rule CRG accepts the late change and offsets the official score so the total stays put; WFTDA 3.5 allows corrections only until the end of the following jam, so JamLine refuses the change and leaves the scorecard alone.
func TestOfficialsCannotChangeAJamScoreAfterTheFollowingJamEnds(t *testing.T) {
	game := newGame(t, engine.StandardFlatTrackRules())
	jam := engine.JamID{Period: 1, Number: 1}
	must(t, game.StartJam(1_000))
	recordScoringTrip(t, game, jam, engine.Home, 2)
	must(t, game.EndJam(11_000))
	must(t, game.StartJam(41_000))
	must(t, game.EndJam(51_000))
	for _, points := range []int{3, 0} {
		if err := game.CorrectTripScore(52_000, jam, engine.Home, 2, engine.TripScore{BeforeStarPass: points}); !errors.Is(err, engine.ErrScoreCorrectionClosed) {
			t.Fatalf("a change after the following jam should be refused, got %v", err)
		}
	}
	if home := scorecard(t, game, jam, engine.Home); home.Trips[1] != (engine.TripScore{BeforeStarPass: 2}) || game.Score().Home != 2 {
		t.Fatalf("the scorecard and score should stay as recorded, got %+v and %+v", home, game.Score())
	}
}

func TestScoringEditsAreClosedAfterRegulationAndCorrectTripScoreAdvancesLastCommand(t *testing.T) {
	game := newGame(t, shortPeriodRules())
	must(t, game.StartJam(1_000))
	must(t, game.EndJam(70_000))
	must(t, game.StartJam(100_000))
	lastJam := engine.JamID{Period: 2, Number: 1}
	recordScoringTrip(t, game, lastJam, engine.Home, 2)
	must(t, game.CorrectTripScore(105_000, lastJam, engine.Home, 2, engine.TripScore{BeforeStarPass: 3}))
	// Stale EndJam after CorrectTripScore must fail (ENG-E01).
	if err := game.EndJam(104_999); !errors.Is(err, engine.ErrStaleTransition) {
		t.Fatalf("stale EndJam after CorrectTripScore should fail, got %v", err)
	}
	must(t, game.EndJam(170_000))
	if err := game.SetTripScore(lastJam, engine.Home, 2, engine.TripScore{BeforeStarPass: 1}); !errors.Is(err, engine.ErrScoreCorrectionClosed) {
		t.Fatalf("SetTripScore in PhaseRegulationEnded should fail, got %v", err)
	}
	if err := game.CorrectTripScore(171_000, lastJam, engine.Home, 2, engine.TripScore{BeforeStarPass: 1}); !errors.Is(err, engine.ErrScoreCorrectionClosed) {
		t.Fatalf("CorrectTripScore in PhaseRegulationEnded should fail, got %v", err)
	}
}
