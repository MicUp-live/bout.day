package contracts

import (
	"math"
	"testing"

	"jamline/internal/engine"
)

func TestOfficialsConfirmAboveLimitTripAndCorrection(t *testing.T) {
	b := newBout(t, engine.StandardFlatTrackRules())
	b.StartJam(1000)
	h := b.Jam(1, 1).Home()
	h.CompletesInitialTripThenScores(6)
	b.ExpectScore(6, 0, "record beyond quick buttons")
	h.Trip(2).Scores(5)
	b.ExpectScore(5, 0, "allow correction above limit")
}

func TestScorekeepersRecordBothTeamsAndCarryScoresIntoTheNextPeriod(t *testing.T) {
	bout := newBout(t, shortPeriodRules())
	first := bout.Jam(1, 1)
	if _, ok := first.Home().LookupScorecard(); ok {
		t.Fatal("the first jam should have no scorecard before the whistle")
	}
	bout.StartJam(1_000)
	first.Home().CompletesInitialTrip()
	first.Away().CompletesInitialTrip()
	first.Home().Trip(2).Scores(4)
	bout.EndJam(65_000)
	first.Away().Trip(2).Scores(3)
	bout.Again("re-reporting the same points is harmless", func() { first.Away().Trip(2).Scores(3) })
	bout.ExpectScore(4, 3, "score should include the last report exactly once")

	bout.StartJam(95_000)
	second := bout.Jam(2, 1)
	second.Home().CompletesInitialTrip()
	second.Home().Trip(2).Scores(2)
	bout.ExpectScore(6, 3, "bout totals should carry forward")

	firstScore, ok := first.Home().LookupScorecard()
	if !ok || len(firstScore.Trips) != 2 || firstScore.Trips[1].BeforeStarPass != 4 {
		t.Fatalf("the previous period's scorecard should stay readable, got %+v", firstScore)
	}
	firstScore.Trips[1].BeforeStarPass = 0
	retained, _ := first.Home().LookupScorecard()
	if retained.Trips[1].BeforeStarPass != 4 {
		t.Fatal("a scorecard reader must not be able to overwrite a recorded trip")
	}
}

func TestScorekeeperSplitsOneTripAtAStarPass(t *testing.T) {
	bout := newBout(t, engine.StandardFlatTrackRules())
	home := bout.Jam(1, 1).Home()
	bout.StartJam(1_000)
	home.CompletesInitialTrip()
	bout.Again("re-tapping a completed trip is harmless", func() { home.CompletesInitialTrip() })
	home.Trip(2).Scores(2)
	home.Trip(2).PassesStar()
	home.Trip(2).SplitsScore(2, 2)
	home.CompletesTrip(2)
	bout.Again("retrying the same star pass should be harmless", func() { home.Trip(2).PassesStar() })
	home.Trip(3).ScoresAfterStarPass(1)
	home.Trip(3).ScoresAfterStarPass(0)

	homeCard, _ := home.LookupScorecard()
	awayCard, _ := bout.Jam(1, 1).Away().LookupScorecard()
	if homeCard.StarPassTrip != 2 || len(homeCard.Trips) != 3 || homeCard.Trips[1] != (engine.TripScore{BeforeStarPass: 2, AfterStarPass: 2}) || awayCard.StarPassTrip != 0 || len(awayCard.Trips) != 1 {
		t.Fatalf("the pass should split one trip and affect only one team, got home %+v and away %+v", homeCard, awayCard)
	}
	bout.ExpectScore(4, 0, "the scoreboard should reflect the corrected total")
}

func TestScorekeeperRecordsTheFinalStarPassAndPointsAfterTheWhistle(t *testing.T) {
	bout := newBout(t, engine.StandardFlatTrackRules())
	away := bout.Jam(1, 1).Away()
	bout.StartJam(1_000)
	away.CompletesInitialTrip()
	bout.EndJam(25_000)
	away.Trip(2).PassesStar()
	away.Trip(2).SplitsScore(1, 3)
	bout.ExpectScore(0, 4, "the scorer should be able to finish the scorecard during lineup")

	bout.StartJam(55_000)
	newJam, _ := bout.Jam(1, 2).Away().LookupScorecard()
	if newJam.StarPassTrip != 0 || len(newJam.Trips) != 1 || newJam.Trips[0] != (engine.TripScore{}) {
		t.Fatalf("the next jam should start with a fresh scorecard, got %+v", newJam)
	}
}

func TestScorekeeperRecordsAStarPassAfterAdvancingTheTrip(t *testing.T) {
	bout := newBout(t, engine.StandardFlatTrackRules())
	home := bout.Jam(1, 1).Home()
	bout.StartJam(1_000)
	home.CompletesTrip(1)
	home.CompletesTrip(2)
	home.Trip(3).Scores(3)
	home.Trip(2).PassesStar()

	scorecard, _ := home.LookupScorecard()
	if scorecard.StarPassTrip != 2 || scorecard.Trips[2] != (engine.TripScore{AfterStarPass: 3}) || bout.Score().Home != 3 {
		t.Fatalf("the late pass should reattribute later trips without changing the total, got %+v", scorecard)
	}
}

func TestTripScoreRejectsNegativeAndScoreOverflow(t *testing.T) {
	rules := engine.StandardFlatTrackRules()
	rules.MaxPointsPerTrip = 0
	bout := newBout(t, rules)
	home := bout.Jam(1, 1).Home()
	bout.StartJam(1_000)
	home.CompletesInitialTrip()
	bout.Refuses(engine.ErrInvalidTripScore, "negative points should fail", func() { home.Trip(2).Scores(-1) })
	home.Trip(2).Scores(math.MaxInt)
	home.CompletesTrip(2)
	bout.Refuses(engine.ErrScoreOverflow, "overflowing team score should fail", func() { home.Trip(3).Scores(1) })

	std := newBout(t, engine.StandardFlatTrackRules())
	stdHome := std.Jam(1, 1).Home()
	std.StartJam(1_000)
	stdHome.CompletesInitialTrip()
	stdHome.Trip(2).Scores(5)
	if std.Score().Home != 5 {
		t.Fatalf("officials may record points above default MaxPointsPerTrip, got %+v", std.Score())
	}
}
