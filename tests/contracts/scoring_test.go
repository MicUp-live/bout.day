package contracts

import (
	"errors"
	"math"
	"testing"

	"jamline/internal/engine"
)

func TestScorekeepersRecordBothTeamsAndCarryScoresIntoTheNextPeriod(t *testing.T) {
	rules := engine.StandardFlatTrackRules()
	rules.PeriodDurationMs = 60_000
	game := newGame(t, rules)
	first := engine.JamID{Period: 1, Number: 1}
	if _, ok := game.TeamJamScore(first, engine.Home); ok {
		t.Fatal("the first jam should have no scorecard before the whistle")
	}
	if err := game.StartJam(1_000); err != nil {
		t.Fatal(err)
	}
	if err := game.SetTripScore(first, engine.Home, 1, engine.TripScore{BeforeStarPass: 1}); !errors.Is(err, engine.ErrInvalidTripScore) {
		t.Fatalf("the opening trip should be scoreless, got %v", err)
	}
	for _, side := range []engine.TeamSide{engine.Home, engine.Away} {
		if err := game.AdvanceTrip(first, side, 1); err != nil {
			t.Fatal(err)
		}
	}
	if err := game.SetTripScore(first, engine.Home, 2, engine.TripScore{BeforeStarPass: 4}); err != nil {
		t.Fatal(err)
	}
	if err := game.EndJam(65_000); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := game.SetTripScore(first, engine.Away, 2, engine.TripScore{BeforeStarPass: 3}); err != nil {
			t.Fatal(err)
		}
	}
	if err := game.AdvanceTrip(first, engine.Away, 2); !errors.Is(err, engine.ErrInvalidTransition) {
		t.Fatalf("no new trip should open after a jam ends, got %v", err)
	}
	if score := game.Score(); score != (engine.BoutScore{Home: 4, Away: 3}) {
		t.Fatalf("score should include the last report exactly once, got %+v", score)
	}
	if err := game.StartJam(95_000); err != nil {
		t.Fatal(err)
	}
	second := engine.JamID{Period: 2, Number: 1}
	if err := game.SetTripScore(first, engine.Home, 2, engine.TripScore{BeforeStarPass: 1}); !errors.Is(err, engine.ErrNotCurrentJam) {
		t.Fatalf("the first jam of the new period must have a distinct scoring identity, got %v", err)
	}
	if err := game.AdvanceTrip(second, engine.Home, 1); err != nil {
		t.Fatal(err)
	}
	if err := game.SetTripScore(second, engine.Home, 2, engine.TripScore{BeforeStarPass: 2}); err != nil {
		t.Fatal(err)
	}
	if score := game.Score(); score != (engine.BoutScore{Home: 6, Away: 3}) {
		t.Fatalf("bout totals should carry forward, got %+v", score)
	}
	firstScore, ok := game.TeamJamScore(first, engine.Home)
	if !ok || len(firstScore.Trips) != 2 || firstScore.Trips[1].BeforeStarPass != 4 {
		t.Fatalf("the previous period's scorecard should stay readable, got %+v", firstScore)
	}
	firstScore.Trips[1].BeforeStarPass = 0
	retained, _ := game.TeamJamScore(first, engine.Home)
	if retained.Trips[1].BeforeStarPass != 4 {
		t.Fatal("a scorecard reader must not be able to overwrite a recorded trip")
	}
}

func TestScorekeeperSplitsOneTripAtAStarPass(t *testing.T) {
	game := newGame(t, engine.StandardFlatTrackRules())
	jam := engine.JamID{Period: 1, Number: 1}
	if err := game.StartJam(1_000); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := game.AdvanceTrip(jam, engine.Home, 1); err != nil {
			t.Fatal(err)
		}
	}
	if err := game.SetTripScore(jam, engine.Home, 2, engine.TripScore{BeforeStarPass: 2}); err != nil {
		t.Fatal(err)
	}
	if err := game.RecordStarPass(jam, engine.Home, 2); err != nil {
		t.Fatal(err)
	}
	if err := game.SetTripScore(jam, engine.Home, 2, engine.TripScore{BeforeStarPass: 2, AfterStarPass: 3}); !errors.Is(err, engine.ErrInvalidTripScore) {
		t.Fatalf("both jammers must share the trip's point limit, got %v", err)
	}
	split := engine.TripScore{BeforeStarPass: 2, AfterStarPass: 2}
	if err := game.SetTripScore(jam, engine.Home, 2, split); err != nil {
		t.Fatal(err)
	}
	if err := game.AdvanceTrip(jam, engine.Home, 2); err != nil {
		t.Fatal(err)
	}
	if err := game.RecordStarPass(jam, engine.Home, 2); err != nil {
		t.Fatalf("retrying the same star pass should be harmless, got %v", err)
	}
	if err := game.RecordStarPass(jam, engine.Home, 3); !errors.Is(err, engine.ErrStarAlreadyPassed) {
		t.Fatalf("a team cannot pass the star again in this jam, got %v", err)
	}
	if err := game.SetTripScore(jam, engine.Home, 3, engine.TripScore{BeforeStarPass: 1}); !errors.Is(err, engine.ErrInvalidTripScore) {
		t.Fatalf("later trips should credit the new jammer, got %v", err)
	}
	if err := game.SetTripScore(jam, engine.Home, 3, engine.TripScore{AfterStarPass: 1}); err != nil {
		t.Fatal(err)
	}
	if err := game.SetTripScore(jam, engine.Home, 3, engine.TripScore{AfterStarPass: 0}); err != nil {
		t.Fatal(err)
	}
	home, _ := game.TeamJamScore(jam, engine.Home)
	away, _ := game.TeamJamScore(jam, engine.Away)
	if home.StarPassTrip != 2 || len(home.Trips) != 3 || home.Trips[1] != split || away.StarPassTrip != 0 || len(away.Trips) != 1 {
		t.Fatalf("the pass should split one trip and affect only one team, got home %+v and away %+v", home, away)
	}
	if score := game.Score(); score != (engine.BoutScore{Home: 4}) {
		t.Fatalf("the scoreboard should reflect the corrected total, got %+v", score)
	}
}

func TestScorekeeperRecordsTheFinalStarPassAndPointsAfterTheWhistle(t *testing.T) {
	game := newGame(t, engine.StandardFlatTrackRules())
	jam := engine.JamID{Period: 1, Number: 1}
	if err := game.StartJam(1_000); err != nil {
		t.Fatal(err)
	}
	if err := game.AdvanceTrip(jam, engine.Away, 1); err != nil {
		t.Fatal(err)
	}
	if err := game.EndJam(25_000); err != nil {
		t.Fatal(err)
	}
	if err := game.RecordStarPass(jam, engine.Away, 2); err != nil {
		t.Fatal(err)
	}
	if err := game.SetTripScore(jam, engine.Away, 2, engine.TripScore{BeforeStarPass: 1, AfterStarPass: 3}); err != nil {
		t.Fatal(err)
	}
	if score := game.Score(); score != (engine.BoutScore{Away: 4}) {
		t.Fatalf("the scorer should be able to finish the scorecard during lineup, got %+v", score)
	}
	if err := game.StartJam(55_000); err != nil {
		t.Fatal(err)
	}
	newJam, _ := game.TeamJamScore(engine.JamID{Period: 1, Number: 2}, engine.Away)
	if newJam.StarPassTrip != 0 || len(newJam.Trips) != 1 || newJam.Trips[0] != (engine.TripScore{}) {
		t.Fatalf("the next jam should start with a fresh scorecard, got %+v", newJam)
	}
}

func TestScorekeeperRecordsAStarPassAfterAdvancingTheTrip(t *testing.T) {
	game := newGame(t, engine.StandardFlatTrackRules())
	jam := engine.JamID{Period: 1, Number: 1}
	if err := game.StartJam(1_000); err != nil {
		t.Fatal(err)
	}
	for _, trip := range []int{1, 2} {
		if err := game.AdvanceTrip(jam, engine.Home, trip); err != nil {
			t.Fatal(err)
		}
	}
	if err := game.SetTripScore(jam, engine.Home, 3, engine.TripScore{BeforeStarPass: 3}); err != nil {
		t.Fatal(err)
	}
	if err := game.RecordStarPass(jam, engine.Home, 2); err != nil {
		t.Fatal(err)
	}
	scorecard, _ := game.TeamJamScore(jam, engine.Home)
	if scorecard.StarPassTrip != 2 || scorecard.Trips[2] != (engine.TripScore{AfterStarPass: 3}) || game.Score().Home != 3 {
		t.Fatalf("the late pass should reattribute later trips without changing the total, got %+v", scorecard)
	}
}

func TestTripScoreRejectsNegativeOverLimitAndScoreOverflow(t *testing.T) {
	rules := engine.StandardFlatTrackRules()
	rules.MaxPointsPerTrip = math.MaxInt
	game := newGame(t, rules)
	jam := engine.JamID{Period: 1, Number: 1}
	must(t, game.StartJam(1_000))
	must(t, game.AdvanceTrip(jam, engine.Home, 1))
	if err := game.SetTripScore(jam, engine.Home, 2, engine.TripScore{BeforeStarPass: -1}); !errors.Is(err, engine.ErrInvalidTripScore) {
		t.Fatalf("negative points should fail, got %v", err)
	}
	must(t, game.SetTripScore(jam, engine.Home, 2, engine.TripScore{BeforeStarPass: math.MaxInt}))
	must(t, game.AdvanceTrip(jam, engine.Home, 2))
	if err := game.SetTripScore(jam, engine.Home, 3, engine.TripScore{BeforeStarPass: 1}); !errors.Is(err, engine.ErrScoreOverflow) {
		t.Fatalf("overflowing team score should fail, got %v", err)
	}

	std := newGame(t, engine.StandardFlatTrackRules())
	must(t, std.StartJam(1_000))
	must(t, std.AdvanceTrip(jam, engine.Home, 1))
	if err := std.SetTripScore(jam, engine.Home, 2, engine.TripScore{BeforeStarPass: 5}); !errors.Is(err, engine.ErrInvalidTripScore) {
		t.Fatalf("points above MaxPointsPerTrip should fail, got %v", err)
	}
}
