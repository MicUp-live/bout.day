package contracts

import (
	"errors"
	"slices"
	"testing"

	"jamline/internal/engine"
)

// Ported from CRG ScoreBoard GameImplTests.testClockUndo_undo; JamLine must end the jam before an official timeout, so the undone transition is the jam end.
func TestScoreboardOperatorUndoesAJamEndAndTheJamKeepsRunning(t *testing.T) {
	game := newGame(t, engine.StandardFlatTrackRules())
	must(t, game.StartJam(1_000))
	must(t, game.EndJam(31_000))
	if got := game.UndoableTransitions(); !slices.Equal(got, []engine.Transition{engine.TransitionEndJam, engine.TransitionStartJam}) {
		t.Fatalf("undo labels = %v", got)
	}
	must(t, game.ClockUndo(33_000))
	state := game.State()
	if state.Phase != engine.PhaseJam || state.Jam != 1 || !state.JamClock.Running || !state.PeriodClock.Running || state.LineupClock.Running ||
		state.JamClock.ComputeDisplayMs(33_000) != 88_000 || state.PeriodClock.ComputeDisplayMs(33_000) != 1_768_000 {
		t.Fatalf("undo should resume the jam as if it never stopped, got %+v", state)
	}
	if got := game.UndoableTransitions(); !slices.Equal(got, []engine.Transition{engine.TransitionStartJam}) {
		t.Fatalf("undo labels after undo = %v", got)
	}
}

// Ported from CRG ScoreBoard GameImplTests.testClockUndoWithClockSync.
func TestScoreboardOperatorUndoesTheFirstJamStart(t *testing.T) {
	game := newGame(t, engine.StandardFlatTrackRules())
	scheduled := game.State()
	must(t, game.StartJam(1_000))
	must(t, game.ClockUndo(1_600))
	if state := game.State(); state != scheduled {
		t.Fatalf("undoing the first jam start should restore the scheduled bout, got %+v", state)
	}
	if _, ok := game.TeamJamScore(engine.JamID{Period: 1, Number: 1}, engine.Home); ok {
		t.Fatal("an undone jam must not keep a scorecard")
	}
	if err := game.ClockUndo(2_000); !errors.Is(err, engine.ErrNothingToUndo) {
		t.Fatalf("nothing should remain to undo, got %v", err)
	}
}

// Ported from CRG ScoreBoard GameImplTests.testJamStartUndoRedo.
func TestScoreboardOperatorRepeatsAnUndoneJamStart(t *testing.T) {
	game := newGame(t, engine.StandardFlatTrackRules())
	next := playJams(t, game, 5, 1_000)
	for i := range 5 {
		now := next + int64(i)*1_000
		must(t, game.StartJam(now))
		if state := game.State(); state.Jam != 6 || state.Period != 1 {
			t.Fatalf("restart %d produced %+v", i, state)
		}
		must(t, game.ClockUndo(now+500))
		if state := game.State(); state.Phase != engine.PhaseLineup || state.Jam != 5 {
			t.Fatalf("undo %d produced %+v", i, state)
		}
		if _, ok := game.TeamJamScore(engine.JamID{Period: 1, Number: 6}, engine.Home); ok {
			t.Fatalf("undo %d left the jam scorecard behind", i)
		}
	}
}

func TestScoreboardOperatorUndoesATimeoutCalledDuringLineup(t *testing.T) {
	game := newGame(t, engine.StandardFlatTrackRules())
	must(t, game.StartJam(1_000))
	must(t, game.EndJam(31_000))
	lineup := game.State()
	must(t, game.StartOfficialTimeout(40_000))
	must(t, game.ClockUndo(42_000))
	state := game.State()
	if state != lineup || state.LineupClock.ComputeDisplayMs(42_000) != 11_000 || state.PeriodClock.ComputeDisplayMs(42_000) != 1_759_000 {
		t.Fatalf("lineup and period clocks should run on through the undone timeout, got %+v", state)
	}
}

// JamLine delta: CRG keeps a single undo snapshot; JamLine keeps the last five clock transitions.
func TestScoreboardOperatorUndoesUpToFiveClockTransitions(t *testing.T) {
	game := newGame(t, engine.StandardFlatTrackRules())
	must(t, game.StartJam(1_000))
	must(t, game.EndJam(11_000))
	afterFirstJam := game.State()
	playJams(t, game, 2, 41_000)
	if got := len(game.UndoableTransitions()); got != 5 {
		t.Fatalf("ring should hold five transitions, holds %d", got)
	}
	for i := range 4 {
		must(t, game.ClockUndo(200_000+int64(i)))
	}
	if state := game.State(); state != afterFirstJam {
		t.Fatalf("four undos should return to the first lineup, got %+v", state)
	}
	must(t, game.ClockUndo(201_000))
	if err := game.ClockUndo(202_000); !errors.Is(err, engine.ErrNothingToUndo) {
		t.Fatalf("the oldest transition should have left the ring, got %v", err)
	}
	if state := game.State(); state.Phase != engine.PhaseJam || state.Jam != 1 {
		t.Fatalf("the fifth undo should reopen the first jam, got %+v", state)
	}
}

// JamLine delta: undoing a jam start removes that jam, so points entered during it leave the bout score.
func TestScoreboardOperatorUndoesAJamStartAfterPointsWereEntered(t *testing.T) {
	game := newGame(t, engine.StandardFlatTrackRules())
	jam := engine.JamID{Period: 1, Number: 1}
	must(t, game.StartJam(1_000))
	recordScoringTrip(t, game, jam, engine.Home, 4)
	must(t, game.ClockUndo(5_000))
	if score := game.Score(); score != (engine.BoutScore{}) {
		t.Fatalf("points from an undone jam should leave the score, got %+v", score)
	}
}

func TestScoreboardOperatorCannotUndoWithAStaleTimestamp(t *testing.T) {
	game := newGame(t, engine.StandardFlatTrackRules())
	must(t, game.StartJam(1_000))
	must(t, game.EndJam(31_000))
	before := game.State()
	if err := game.ClockUndo(30_000); !errors.Is(err, engine.ErrStaleTransition) || game.State() != before {
		t.Fatalf("a stale undo must not change the bout, got %v and %+v", err, game.State())
	}
}

func TestPenaltyBoxTimersFollowAnUndoneJamStart(t *testing.T) {
	game := newGame(t, engine.StandardFlatTrackRules())
	next := playJams(t, game, 1, 1_000)
	id, err := game.StartBoxTrip(next-5_000, engine.Home, "12", 1)
	must(t, err)
	must(t, game.StartJam(next))
	must(t, game.ClockUndo(next+4_000))
	trip, _ := game.BoxTrip(next+4_000, id)
	if trip.Served.Running || trip.RemainingMs(next+4_000) != 30_000 {
		t.Fatalf("undoing the jam start should pause the box timer at its seated value, got %+v", trip)
	}
}

// Mirrors CRG BoxTripImpl.restoreSnapshot: a trip seated during reverted time keeps its seat but loses the time it served.
func TestUndoingAJamStartRewindsATripSeatedDuringThatJam(t *testing.T) {
	game := newGame(t, engine.StandardFlatTrackRules())
	next := playJams(t, game, 1, 1_000)
	must(t, game.StartJam(next))
	id, err := game.StartBoxTrip(next+1_000, engine.Home, "12", 1)
	must(t, err)
	must(t, game.ClockUndo(next+11_000))
	trip, ok := game.BoxTrip(next+11_000, id)
	if !ok || trip.Ended || trip.Served.Running || trip.RemainingMs(next+11_000) != 30_000 ||
		trip.StartedInJam != (engine.JamID{Period: 1, Number: 1}) || !trip.StartedBetweenJams {
		t.Fatalf("the sit should stay with no time served and no reference to the undone jam, got %+v", trip)
	}
	must(t, game.StartJam(next+12_000))
	if trip, _ = game.BoxTrip(next+22_000, id); trip.RemainingMs(next+22_000) != 20_000 {
		t.Fatalf("the rewound trip should serve from the next jam start, got %+v", trip)
	}
}

func TestUndoingAJamStartRewindsServedTimeButKeepsTrackerActions(t *testing.T) {
	game := newGame(t, engine.StandardFlatTrackRules())
	next := playJams(t, game, 1, 1_000)
	stopped, err := game.StartBoxTrip(next-10_000, engine.Home, "12", 1)
	must(t, err)
	released, err := game.StartBoxTrip(next-9_000, engine.Away, "7", 2)
	must(t, err)
	must(t, game.StartJam(next))
	must(t, game.SetBoxTripTimingStopped(next+8_000, stopped, true))
	must(t, game.AddBoxTripPenalty(next+8_000, stopped))
	must(t, game.EndBoxTrip(next+5_000+4_000, released))
	must(t, game.ClockUndo(next+10_000))
	trip, _ := game.BoxTrip(next+10_000, stopped)
	if trip.Ended || !trip.TimingStopped || trip.Penalties != 2 || trip.Served.Running || trip.RemainingMs(next+10_000) != 60_000 {
		t.Fatalf("undo should drop the 8s served in the undone jam but keep Time Stopped and the added penalty, got %+v", trip)
	}
	trip, _ = game.BoxTrip(next+10_000, released)
	if !trip.Ended || trip.EndedAtExpiry || trip.RemainingMs(next+10_000) != 60_000 ||
		trip.EndedInJam != (engine.JamID{Period: 1, Number: 1}) || !trip.EndedBetweenJams {
		t.Fatalf("a tracker release stays ended, with its served time rewound and no reference to the undone jam, got %+v", trip)
	}
	must(t, game.StartJam(next+11_000))
	if trip, _ = game.BoxTrip(next+21_000, stopped); trip.Served.Running || trip.RemainingMs(next+21_000) != 60_000 {
		t.Fatalf("Time Stopped should hold through the next jam, got %+v", trip)
	}
}

func TestUndoingAJamStartReopensATripThatRanOutDuringThatJam(t *testing.T) {
	game := newGame(t, engine.StandardFlatTrackRules())
	next := playJams(t, game, 1, 1_000)
	seated, err := game.StartBoxTrip(next-10_000, engine.Home, "12", 1)
	must(t, err)
	must(t, game.StartJam(next))
	during, err := game.StartBoxTrip(next+1_000, engine.Away, "7", 1)
	must(t, err)
	if trip, _ := game.BoxTrip(next+40_000, seated); !trip.Ended || !trip.EndedAtExpiry {
		t.Fatalf("the trip should have run out at 30s, got %+v", trip)
	}
	must(t, game.ClockUndo(next+40_000))
	for _, id := range []engine.BoxTripID{seated, during} {
		trip, _ := game.BoxTrip(next+40_000, id)
		if trip.Ended || trip.EndedAtExpiry || trip.Served.Running || trip.RemainingMs(next+40_000) != 30_000 {
			t.Fatalf("time running out in an undone jam never happened, so trip %d should be open with 30s left, got %+v", id, trip)
		}
	}
}

// JamLine delta: CRG ties a box trip to one fielding, so it has no second open trip for a skater to reconcile.
func TestUndoingAJamStartKeepsTheNewerSitWhenTheSkaterWasReseated(t *testing.T) {
	game := newGame(t, engine.StandardFlatTrackRules())
	next := playJams(t, game, 1, 1_000)
	first, err := game.StartBoxTrip(next-10_000, engine.Home, "12", 1)
	must(t, err)
	must(t, game.StartJam(next))
	second, err := game.StartBoxTrip(next+32_000, engine.Home, "12", 1)
	must(t, err)
	must(t, game.ClockUndo(next+35_000))
	open := 0
	for _, trip := range game.BoxTrips(next + 35_000) {
		if !trip.Ended && trip.SkaterID == "12" {
			open++
		}
	}
	older, _ := game.BoxTrip(next+35_000, first)
	newer, _ := game.BoxTrip(next+35_000, second)
	if open != 1 || newer.Ended || newer.Served.Running || newer.RemainingMs(next+35_000) != 30_000 ||
		!older.Ended || older.EndedAtExpiry || older.RemainingMs(next+35_000) != 30_000 || older.EndedInJam != (engine.JamID{Period: 1, Number: 1}) {
		t.Fatalf("the newer sit should be the only open trip, got older %+v newer %+v", older, newer)
	}
}

func TestUndoingAJamEndKeepsBoxTimeRunningFromTheOriginalStart(t *testing.T) {
	game := newGame(t, engine.StandardFlatTrackRules())
	must(t, game.StartJam(1_000))
	id, err := game.StartBoxTrip(2_000, engine.Home, "12", 1)
	must(t, err)
	must(t, game.EndJam(20_000))
	must(t, game.ClockUndo(25_000))
	trip, _ := game.BoxTrip(25_000, id)
	if trip.Ended || !trip.Served.Running || trip.RemainingMs(25_000) != 7_000 {
		t.Fatalf("the reopened jam should keep serving box time as if it never ended, got %+v", trip)
	}
	trip, _ = game.BoxTrip(40_000, id)
	if !trip.Ended || !trip.EndedAtExpiry || trip.EndedBetweenJams || trip.EndedInJam != (engine.JamID{Period: 1, Number: 1}) || trip.Served.BaseMs != 30_000 {
		t.Fatalf("the trip should end at 32s, inside the reopened jam, got %+v", trip)
	}
}

// Ported from CRG ScoreBoard GameImplTests.testJamStartUndoAfterPeriodEnd. JamLine delta: CRG starts that jam early in intermission as jam 6 of the expired period; WFTDA 1.1 ends the period when its clock reaches zero between jams, so JamLine opens period two and undo returns to the closed period.
func TestScoreboardOperatorUndoesAJamStartAfterThePeriodEnded(t *testing.T) {
	rules := engine.StandardFlatTrackRules()
	rules.PeriodDurationMs = 190_000
	game := newGame(t, rules)
	next := playJams(t, game, 5, 1_000)
	if err := game.StartJam(next); !errors.Is(err, engine.ErrInvalidTransition) {
		t.Fatalf("no jam starts in a period whose clock ran out during lineup, got %v", err)
	}
	must(t, game.EndPeriod(next))
	closed := game.State()
	if closed.Phase != engine.PhaseBetweenPeriods || closed.Period != 1 || closed.Jam != 5 || closed.PeriodClock.BaseMs != 0 {
		t.Fatalf("the period should have ended at its expiry, got %+v", closed)
	}
	must(t, game.StartJam(next))
	if state := game.State(); state.Period != 2 || state.Jam != 1 {
		t.Fatalf("the start should open period two, got %+v", state)
	}
	must(t, game.ClockUndo(next+1_000))
	if state := game.State(); state != closed {
		t.Fatalf("undo should return to the closed period, got %+v", state)
	}
	if _, ok := game.TeamJamScore(engine.JamID{Period: 2, Number: 1}, engine.Home); ok {
		t.Fatal("the undone jam must not keep a scorecard")
	}
	if _, ok := game.TeamJamScore(engine.JamID{Period: 1, Number: 5}, engine.Home); !ok {
		t.Fatal("the last jam of the period should keep its scorecard")
	}
}
