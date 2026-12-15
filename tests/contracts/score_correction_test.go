package contracts

import (
	"net/http"
	"testing"
	"time"

	"jamline/internal/engine"
	"jamline/internal/service"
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

// Story: nso-snapshot exposes every jam's scoring trips so a scorekeeper can inspect and correct a prior jam via correct_trip_score.
func TestNSOSnapshotJamHistorySupportsPriorJamTripCorrection(t *testing.T) {
	clock := newTestClock()
	b := newBackendWith(t, func(c *service.Config, _ *service.HandlerConfig) { c.Now = clock.Now })
	o := b.newOwner(t)
	bout := o.newBout(t)
	sbo := o.claim(t, bout, "sbo", "desk", "Alex")
	sk1 := o.claim(t, bout, "sk1", "ipad", "Ben")

	b.command(t, sbo, bout.ID, service.Command{Type: "start_jam"})
	b.command(t, sk1, bout.ID, service.Command{Type: "advance_trip", Period: 1, Jam: 1, Trip: 1})
	b.command(t, sk1, bout.ID, service.Command{Type: "set_trip_score", Period: 1, Jam: 1, Trip: 2, Points: service.TripPoints{BeforeStarPass: 2}})
	clock.advance(20 * time.Second)
	b.command(t, sbo, bout.ID, service.Command{Type: "end_jam"})
	clock.advance(30 * time.Second)
	b.command(t, sbo, bout.ID, service.Command{Type: "start_jam"})
	b.command(t, sk1, bout.ID, service.Command{Type: "advance_trip", Period: 1, Jam: 2, Trip: 1})
	b.command(t, sk1, bout.ID, service.Command{Type: "set_trip_score", Period: 1, Jam: 2, Trip: 2, Points: service.TripPoints{BeforeStarPass: 1}})

	dev := b.browser(t)
	auth := map[string]string{"Authorization": "Bearer " + sk1}
	var snap service.NSOSnapshot
	dev.into(dev.do(http.MethodGet, "/api/bouts/"+bout.ID+"/nso-snapshot", auth, nil), &snap)
	if len(snap.JamScores) != 2 || snap.JamScores[0].Jam != 1 || snap.JamScores[0].Home.Points != 2 {
		t.Fatalf("expected Jam 1 score history in nso-snapshot, got %+v", snap.JamScores)
	}

	b.command(t, sk1, bout.ID, service.Command{Type: "correct_trip_score", Period: 1, Jam: 1, Trip: 2, Points: service.TripPoints{BeforeStarPass: 4}})
	dev.into(dev.do(http.MethodGet, "/api/bouts/"+bout.ID+"/nso-snapshot", auth, nil), &snap)
	if snap.State.Score.Home != 5 || snap.JamScores[0].Home.Points != 4 || snap.JamScores[0].Home.Trips[1].BeforeStarPass != 4 {
		t.Fatalf("prior-jam correct_trip_score did not update total and jam_scores: score=%+v jams=%+v", snap.State.Score, snap.JamScores)
	}
}
