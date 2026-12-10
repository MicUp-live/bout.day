package contracts

import (
	"testing"

	"jamline/internal/engine"
)

func TestOfficialsCorrectThePreviousJamAcrossPeriods(t *testing.T) {
	rules := engine.StandardFlatTrackRules()
	rules.PeriodDurationMs = 240_000
	bout := newBout(t, rules)
	bout.StartJam(1_000)
	first := bout.Jam(1, 1)
	first.Home().CompletesInitialTripThenScores(1)
	bout.EndJam(110_000)
	bout.StartJam(140_000)
	lastOfPeriod := bout.Jam(1, 2)
	lastOfPeriod.Home().CompletesInitialTripThenScores(2)
	// The late-game cutoff does not apply in the first period.
	first.Home().Trip(2).CorrectedTo(141_000, 2)
	bout.EndJam(245_000)
	bout.StartJam(275_000)
	firstOfNextPeriod := bout.Jam(2, 1)
	firstOfNextPeriod.Away().CompletesInitialTripThenScores(1)
	clocks := bout.State()
	lastOfPeriod.Home().Trip(2).CorrectedTo(276_000, 1)
	bout.Again("repeating a correction is harmless", func() { lastOfPeriod.Home().Trip(2).CorrectedTo(276_000, 1) })
	bout.ExpectScore(3, 1, "the correction should apply once to the previous period")
	for _, want := range []struct {
		team   boutTeam
		points int
	}{
		{team: first.Home(), points: 2},
		{team: lastOfPeriod.Home(), points: 1},
		{team: firstOfNextPeriod.Away(), points: 1},
	} {
		card, ok := want.team.LookupScorecard()
		if !ok || len(card.Trips) != 2 || card.Trips[1] != (engine.TripScore{BeforeStarPass: want.points}) {
			t.Fatalf("jam %+v should retain its own trip score, got %+v", want.team.jam, card)
		}
	}
	if bout.State() != clocks {
		t.Fatal("score corrections should leave the clock state intact")
	}
	bout.EndJam(300_000)
	// Officials may correct earlier jams at any time.
	lastOfPeriod.Home().Trip(2).CorrectedTo(300_000, 3)
	bout.ExpectScore(5, 1, "unexpected score after late correction")
}

func TestOfficialsCanCorrectEarlierJamScoresAtAnyTimeAndRejectStaleTimestamps(t *testing.T) {
	rules := engine.StandardFlatTrackRules()
	rules.Periods = 1
	rules.PeriodDurationMs = 240_000
	bout := newBout(t, rules)
	home := bout.Jam(1, 1).Home()
	bout.StartJam(1_000)
	home.CompletesInitialTripThenScores(1)
	bout.EndJam(60_000)
	bout.StartJam(120_000)
	current := bout.Jam(1, 2).Away()
	current.CompletesInitialTripThenScores(1)
	bout.Refuses(engine.ErrStaleTransition, "the correction should use current server time", func() { home.Trip(2).CorrectedTo(119_000, 4) })
	home.Trip(2).CorrectedTo(121_001, 3)
	bout.EndJam(130_000)
	bout.StartJam(160_000)
	current.Trip(2).CorrectedTo(160_000, 3)
	bout.ExpectScore(3, 3, "the scoreboard should apply official score corrections freely")
}

func TestScoringEditsAreClosedAfterRegulationAndCorrectTripScoreAdvancesLastCommand(t *testing.T) {
	bout := newBout(t, shortPeriodRules())
	bout.StartJam(1_000)
	bout.EndJam(70_000)
	bout.StartJam(100_000)
	lastJam := bout.Jam(2, 1).Home()
	lastJam.CompletesInitialTripThenScores(2)
	lastJam.Trip(2).CorrectedTo(105_000, 3)
	// Stale EndJam after CorrectTripScore must fail (ENG-E01).
	bout.Refuses(engine.ErrStaleTransition, "stale EndJam after CorrectTripScore should fail", func() { bout.EndJam(104_999) })
	bout.EndJam(170_000)
	// Final-jam score reconciliation stays open after the final whistle until HNSO finalizes the bout.
	lastJam.Trip(2).Scores(4)
	lastJam.Trip(2).CorrectedTo(171_000, 3)
	if got := bout.Score().Home; got != 3 {
		t.Fatalf("final-jam reconciliation in PhaseRegulationEnded should update score, got %d", got)
	}
}
