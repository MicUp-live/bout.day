package contracts

import (
	"errors"
	"testing"

	"jamline/internal/engine"
)

type bout struct {
	t     *testing.T
	game  *engine.Game
	retry string
	// refused collects the first error inside Refuses so commands report instead of failing the test.
	refused *error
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

func (b *bout) Accepts(err error) {
	b.t.Helper()
	switch {
	case b.refused != nil:
		if *b.refused == nil {
			*b.refused = err
		}
	case err != nil && b.retry != "":
		b.t.Fatalf("%s, got %v", b.retry, err)
	case err != nil:
		b.t.Fatal(err)
	}
}

func (b *bout) Again(reason string, command func()) {
	b.t.Helper()
	if reason == "" {
		b.t.Fatal("a repeated command needs a reason")
	}
	b.retry = reason
	defer func() { b.retry = "" }()
	command()
}

func (b *bout) attempt(command func()) error {
	b.t.Helper()
	var got error
	b.refused = &got
	defer func() { b.refused = nil }()
	command()
	return got
}

func (b *bout) Refuses(want error, why string, command func()) {
	b.t.Helper()
	if got := b.attempt(command); !errors.Is(got, want) {
		b.t.Fatalf("%s: want %v, got %v", why, want, got)
	}
}

func (b *bout) StartJam(atMs int64) *bout {
	b.t.Helper()
	b.Accepts(b.game.StartJam(atMs))
	return b
}

func (b *bout) EndJam(atMs int64) *bout {
	b.t.Helper()
	b.Accepts(b.game.EndJam(atMs))
	return b
}

func (b *bout) MarksInjuryContinuation(atMs int64, upcoming bool) *bout {
	b.t.Helper()
	b.Accepts(b.game.SetInjuryContinuationUpcoming(atMs, upcoming))
	return b
}

func (b *bout) StartOvertimeJam() boutJam {
	b.t.Helper()
	return boutJam{bout: b, jam: startOvertimeJam(b.t, b.game)}
}

func (b *bout) Jam(period, number int) boutJam {
	b.t.Helper()
	return boutJam{bout: b, jam: engine.JamID{Period: period, Number: number}}
}

func (b *bout) Score() engine.BoutScore {
	b.t.Helper()
	return b.game.Score()
}

func (b *bout) State() engine.GameState {
	b.t.Helper()
	return b.game.State()
}

func (b *bout) UndoableTransitions() []engine.Transition {
	b.t.Helper()
	return b.game.UndoableTransitions()
}

func (b *bout) UndoesClock(atMs int64) *bout {
	b.t.Helper()
	b.Accepts(b.game.ClockUndo(atMs))
	return b
}

func (b *bout) ExpectScore(home, away int, why string) {
	b.t.Helper()
	if score := b.Score(); score != (engine.BoutScore{Home: home, Away: away}) {
		b.t.Fatalf("%s, got %+v", why, score)
	}
}

func (j boutJam) Home() boutTeam {
	j.t.Helper()
	return boutTeam{boutJam: j, side: engine.Home}
}

func (j boutJam) Away() boutTeam {
	j.t.Helper()
	return boutTeam{boutJam: j, side: engine.Away}
}

func (tm boutTeam) Trip(trip int) boutTrip {
	tm.t.Helper()
	return boutTrip{boutTeam: tm, trip: trip}
}

func (tm boutTeam) LookupScorecard() (engine.TeamJamScore, bool) {
	tm.t.Helper()
	return tm.game.TeamJamScore(tm.jam, tm.side)
}

func (tm boutTeam) Scorecard() engine.TeamJamScore {
	tm.t.Helper()
	return scorecard(tm.t, tm.game, tm.jam, tm.side)
}

func (tm boutTeam) CompletesTrip(trip int) boutTeam {
	tm.t.Helper()
	tm.Accepts(tm.game.AdvanceTrip(tm.jam, tm.side, trip))
	return tm
}

func (tm boutTeam) CompletesInitialTrip() boutTeam {
	tm.t.Helper()
	return tm.CompletesTrip(1)
}

func (tm boutTeam) CompletesInitialTripThenScores(points int) boutTeam {
	tm.t.Helper()
	tm.CompletesInitialTrip().Trip(2).Scores(points)
	return tm
}

func (tm boutTeam) RemovesTrip(trip int) boutTeam {
	tm.t.Helper()
	tm.Accepts(tm.game.RemoveScoringTrip(tm.jam, tm.side, trip))
	return tm
}

func (tm boutTeam) ClearsStarPass() boutTeam {
	tm.t.Helper()
	tm.Accepts(tm.game.ClearStarPass(tm.jam, tm.side))
	return tm
}

func (tm boutTeam) EarnsLead() boutTeam {
	tm.t.Helper()
	tm.Accepts(tm.game.SetLead(tm.jam, tm.side, true))
	return tm
}

func (tm boutTeam) MarksLost(lost bool) boutTeam {
	tm.t.Helper()
	tm.Accepts(tm.game.SetLost(tm.jam, tm.side, lost))
	return tm
}

func (tm boutTeam) CallsOff(atMs int64) boutTeam {
	tm.t.Helper()
	tm.Accepts(tm.game.SetCalloff(atMs, tm.jam, tm.side, true))
	return tm
}

func (tm boutTeam) ClearsCalloff(atMs int64) boutTeam {
	tm.t.Helper()
	tm.Accepts(tm.game.SetCalloff(atMs, tm.jam, tm.side, false))
	return tm
}

func (tm boutTeam) CallsInjury(atMs int64) boutTeam {
	tm.t.Helper()
	tm.Accepts(tm.game.SetInjury(atMs, tm.jam, tm.side, true))
	return tm
}

func (tr boutTrip) score(points engine.TripScore) boutTrip {
	tr.t.Helper()
	tr.Accepts(tr.game.SetTripScore(tr.jam, tr.side, tr.trip, points))
	return tr
}

func (tr boutTrip) Scores(points int) boutTrip {
	tr.t.Helper()
	return tr.score(engine.TripScore{BeforeStarPass: points})
}

func (tr boutTrip) ScoresAfterStarPass(points int) boutTrip {
	tr.t.Helper()
	return tr.score(engine.TripScore{AfterStarPass: points})
}

func (tr boutTrip) SplitsScore(before, after int) boutTrip {
	tr.t.Helper()
	return tr.score(engine.TripScore{BeforeStarPass: before, AfterStarPass: after})
}

func (tr boutTrip) PassesStar() boutTrip {
	tr.t.Helper()
	tr.Accepts(tr.game.RecordStarPass(tr.jam, tr.side, tr.trip))
	return tr
}

func (tr boutTrip) CorrectedTo(atMs int64, points int) boutTrip {
	tr.t.Helper()
	tr.Accepts(tr.game.CorrectTripScore(atMs, tr.jam, tr.side, tr.trip, engine.TripScore{BeforeStarPass: points}))
	return tr
}
