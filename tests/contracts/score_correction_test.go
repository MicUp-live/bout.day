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
	if err := game.CorrectTripScore(300_000, lastOfPeriod, engine.Home, 2, engine.TripScore{BeforeStarPass: 3}); err != nil {
		t.Fatalf("officials may correct earlier jams at any time, got %v", err)
	}
	if score := game.Score(); score != (engine.BoutScore{Home: 5, Away: 1}) {
		t.Fatalf("unexpected score after late correction, got %+v", score)
	}
}

func TestOfficialsCanCorrectEarlierJamScoresAtAnyTimeAndRejectStaleTimestamps(t *testing.T) {
	rules := engine.StandardFlatTrackRules()
	rules.Periods = 1
	rules.PeriodDurationMs = 240_000
	game := newGame(t, rules)
	jam := engine.JamID{Period: 1, Number: 1}
	must(t, game.StartJam(1_000))
	recordScoringTrip(t, game, jam, engine.Home, 1)
	must(t, game.EndJam(60_000))
	must(t, game.StartJam(120_000))
	current := engine.JamID{Period: 1, Number: 2}
	recordScoringTrip(t, game, current, engine.Away, 1)
	if err := game.CorrectTripScore(119_000, jam, engine.Home, 2, engine.TripScore{BeforeStarPass: 4}); !errors.Is(err, engine.ErrStaleTransition) {
		t.Fatalf("the correction should use current server time, got %v", err)
	}
	must(t, game.CorrectTripScore(121_001, jam, engine.Home, 2, engine.TripScore{BeforeStarPass: 3}))
	must(t, game.EndJam(130_000))
	must(t, game.StartJam(160_000))
	must(t, game.CorrectTripScore(160_000, current, engine.Away, 2, engine.TripScore{BeforeStarPass: 3}))
	if score := game.Score(); score != (engine.BoutScore{Home: 3, Away: 3}) {
		t.Fatalf("the scoreboard should apply official score corrections freely, got %+v", score)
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
	// Final-jam score reconciliation stays open after the final whistle until HNSO finalizes the bout.
	must(t, game.SetTripScore(lastJam, engine.Home, 2, engine.TripScore{BeforeStarPass: 4}))
	must(t, game.CorrectTripScore(171_000, lastJam, engine.Home, 2, engine.TripScore{BeforeStarPass: 3}))
	if got := game.Score().Home; got != 3 {
		t.Fatalf("final-jam reconciliation in PhaseRegulationEnded should update score, got %d", got)
	}
}
