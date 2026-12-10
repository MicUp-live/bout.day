package contracts

import (
	"errors"
	"testing"

	"jamline/internal/engine"
)

type bout struct {
	t    *testing.T
	game *engine.Game
}

type boutJam struct {
	*bout
	jam engine.JamID
}

type boutTeam struct {
	boutJam
	side engine.TeamSide
}

type boutTrip struct {
	boutTeam
	trip int
}

func newBout(t *testing.T, rules engine.Ruleset) *bout {
	t.Helper()
	return &bout{t: t, game: newGame(t, rules)}
}

func (b *bout) StartJam(atMs int64) *bout {
	b.t.Helper()
	must(b.t, b.game.StartJam(atMs))
	return b
}

func (b *bout) EndJam(atMs int64) *bout {
	b.t.Helper()
	must(b.t, b.game.EndJam(atMs))
	return b
}

func (b *bout) Jam(period, number int) boutJam {
	return boutJam{bout: b, jam: engine.JamID{Period: period, Number: number}}
}

func (j boutJam) Home() boutTeam { return boutTeam{boutJam: j, side: engine.Home} }

func (j boutJam) Away() boutTeam { return boutTeam{boutJam: j, side: engine.Away} }

func (tm boutTeam) Trip(trip int) boutTrip { return boutTrip{boutTeam: tm, trip: trip} }

func (tm boutTeam) AdvancesTrip(trip int) boutTeam {
	tm.t.Helper()
	must(tm.t, tm.game.AdvanceTrip(tm.jam, tm.side, trip))
	return tm
}

func (tm boutTeam) CompletesInitialTrip() boutTeam {
	tm.t.Helper()
	return tm.AdvancesTrip(1)
}

func (tm boutTeam) Scorecard() (engine.TeamJamScore, bool) {
	return tm.game.TeamJamScore(tm.jam, tm.side)
}

func (tm boutTeam) ExpectNoScorecard(why string) {
	tm.t.Helper()
	if _, ok := tm.Scorecard(); ok {
		tm.t.Fatal(why)
	}
}

func (tr boutTrip) setScore(points engine.TripScore) error {
	return tr.game.SetTripScore(tr.jam, tr.side, tr.trip, points)
}

func (tr boutTrip) Scores(points int) boutTrip {
	tr.t.Helper()
	must(tr.t, tr.setScore(engine.TripScore{BeforeStarPass: points}))
	return tr
}

func (tr boutTrip) ScoresAfterStarPass(points int) boutTrip {
	tr.t.Helper()
	must(tr.t, tr.setScore(engine.TripScore{AfterStarPass: points}))
	return tr
}

func (tr boutTrip) SplitsScore(before, after int) boutTrip {
	tr.t.Helper()
	must(tr.t, tr.setScore(engine.TripScore{BeforeStarPass: before, AfterStarPass: after}))
	return tr
}

func (tr boutTrip) ExpectScoresRefused(points int, want error, why string) boutTrip {
	tr.t.Helper()
	if err := tr.setScore(engine.TripScore{BeforeStarPass: points}); !errors.Is(err, want) {
		tr.t.Fatalf("%s, got %v", why, err)
	}
	return tr
}

func (tr boutTrip) RecordsStarPass(why ...string) boutTrip {
	tr.t.Helper()
	if err := tr.game.RecordStarPass(tr.jam, tr.side, tr.trip); err != nil {
		if len(why) > 0 {
			tr.t.Fatalf("%s, got %v", why[0], err)
		}
		tr.t.Fatal(err)
	}
	return tr
}

func (b *bout) ExpectScore(home, away int, why string) {
	b.t.Helper()
	if score := b.game.Score(); score != (engine.BoutScore{Home: home, Away: away}) {
		b.t.Fatalf("%s, got %+v", why, score)
	}
}
