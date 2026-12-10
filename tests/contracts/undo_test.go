package contracts

import (
	"slices"
	"testing"

	"jamline/internal/engine"
)

// Ported from CRG ScoreBoard GameImplTests.testClockUndo_undo; JamLine must end the jam before an official timeout, so the undone transition is the jam end.
func TestScoreboardOperatorUndoesAJamEndAndTheJamKeepsRunning(t *testing.T) {
	bout := newBout(t, engine.StandardFlatTrackRules())
	bout.StartJam(1_000)
	bout.EndJam(31_000)
	if got := bout.UndoableTransitions(); !slices.Equal(got, []engine.Transition{engine.TransitionEndJam, engine.TransitionStartJam}) {
		t.Fatalf("undo labels = %v", got)
	}
	bout.ClockUndo(33_000)
	state := bout.State()
	if state.Phase != engine.PhaseJam || state.Jam != 1 || !state.JamClock.Running || !state.PeriodClock.Running || state.LineupClock.Running ||
		state.JamClock.ComputeDisplayMs(33_000) != 88_000 || state.PeriodClock.ComputeDisplayMs(33_000) != 1_768_000 {
		t.Fatalf("undo should resume the jam as if it never stopped, got %+v", state)
	}
	if got := bout.UndoableTransitions(); !slices.Equal(got, []engine.Transition{engine.TransitionStartJam}) {
		t.Fatalf("undo labels after undo = %v", got)
	}
}

// Ported from CRG ScoreBoard GameImplTests.testClockUndoWithClockSync.
func TestScoreboardOperatorUndoesTheFirstJamStart(t *testing.T) {
	bout := newBout(t, engine.StandardFlatTrackRules())
	scheduled := bout.State()
	bout.StartJam(1_000)
	bout.ClockUndo(1_600)
	if state := bout.State(); state != scheduled {
		t.Fatalf("undoing the first jam start should restore the scheduled bout, got %+v", state)
	}
	if _, ok := bout.Jam(1, 1).Home().LookupScorecard(); ok {
		t.Fatal("an undone jam must not keep a scorecard")
	}
	bout.Refuses(engine.ErrNothingToUndo, "nothing should remain to undo", func() { bout.ClockUndo(2_000) })
}

// Ported from CRG ScoreBoard GameImplTests.testJamStartUndoRedo.
func TestScoreboardOperatorRepeatsAnUndoneJamStart(t *testing.T) {
	bout := newBout(t, engine.StandardFlatTrackRules())
	next := bout.PlayJams(5, 1_000)
	for i := range 5 {
		now := next + int64(i)*1_000
		bout.StartJam(now)
		if state := bout.State(); state.Jam != 6 || state.Period != 1 {
			t.Fatalf("restart %d produced %+v", i, state)
		}
		bout.ClockUndo(now + 500)
		if state := bout.State(); state.Phase != engine.PhaseLineup || state.Jam != 5 {
			t.Fatalf("undo %d produced %+v", i, state)
		}
		if _, ok := bout.Jam(1, 6).Home().LookupScorecard(); ok {
			t.Fatalf("undo %d left the jam scorecard behind", i)
		}
	}
}

func TestScoreboardOperatorUndoesATimeoutCalledDuringLineup(t *testing.T) {
	bout := newBout(t, engine.StandardFlatTrackRules())
	bout.StartJam(1_000)
	bout.EndJam(31_000)
	lineup := bout.State()
	bout.StartOfficialTimeout(40_000)
	bout.ClockUndo(42_000)
	state := bout.State()
	if state != lineup || state.LineupClock.ComputeDisplayMs(42_000) != 11_000 || state.PeriodClock.ComputeDisplayMs(42_000) != 1_759_000 {
		t.Fatalf("lineup and period clocks should run on through the undone timeout, got %+v", state)
	}
}

// JamLine delta: CRG keeps a single undo snapshot; JamLine keeps the last five clock transitions.
func TestScoreboardOperatorUndoesUpToFiveClockTransitions(t *testing.T) {
	bout := newBout(t, engine.StandardFlatTrackRules())
	bout.StartJam(1_000)
	bout.EndJam(11_000)
	afterFirstJam := bout.State()
	bout.PlayJams(2, 41_000)
	if got := len(bout.UndoableTransitions()); got != 5 {
		t.Fatalf("ring should hold five transitions, holds %d", got)
	}
	for i := range 4 {
		bout.ClockUndo(200_000 + int64(i))
	}
	if state := bout.State(); state != afterFirstJam {
		t.Fatalf("four undos should return to the first lineup, got %+v", state)
	}
	bout.ClockUndo(201_000)
	bout.Refuses(engine.ErrNothingToUndo, "the oldest transition should have left the ring", func() { bout.ClockUndo(202_000) })
	if state := bout.State(); state.Phase != engine.PhaseJam || state.Jam != 1 {
		t.Fatalf("the fifth undo should reopen the first jam, got %+v", state)
	}
}

// JamLine delta: undoing a jam start removes that jam, so points entered during it leave the bout score.
func TestScoreboardOperatorUndoesAJamStartAfterPointsWereEntered(t *testing.T) {
	bout := newBout(t, engine.StandardFlatTrackRules())
	bout.StartJam(1_000)
	bout.Jam(1, 1).Home().CompletesInitialTripThenScores(4)
	bout.ClockUndo(5_000)
	if score := bout.Score(); score != (engine.BoutScore{}) {
		t.Fatalf("points from an undone jam should leave the score, got %+v", score)
	}
}

func TestScoreboardOperatorCannotUndoWithAStaleTimestamp(t *testing.T) {
	bout := newBout(t, engine.StandardFlatTrackRules())
	bout.StartJam(1_000)
	bout.EndJam(31_000)
	bout.RefusesLeavingState(engine.ErrStaleTransition, "a stale undo must not change the bout", func() { bout.ClockUndo(30_000) })
}

func TestPenaltyBoxTimersFollowAnUndoneJamStart(t *testing.T) {
	bout := newBout(t, engine.StandardFlatTrackRules())
	next := bout.PlayJams(1, 1_000)
	id := bout.StartBoxTrip(next-5_000, engine.Home, "12", 1)
	bout.StartJam(next)
	bout.ClockUndo(next + 4_000)
	trip, _ := bout.BoxTrip(next+4_000, id)
	if trip.Served.Running || trip.RemainingMs(next+4_000) != 30_000 {
		t.Fatalf("undoing the jam start should pause the box timer at its seated value, got %+v", trip)
	}
}

// Mirrors CRG BoxTripImpl.restoreSnapshot: a trip seated during reverted time keeps its seat but loses the time it served.
func TestUndoingAJamStartRewindsATripSeatedDuringThatJam(t *testing.T) {
	bout := newBout(t, engine.StandardFlatTrackRules())
	next := bout.PlayJams(1, 1_000)
	bout.StartJam(next)
	id := bout.StartBoxTrip(next+1_000, engine.Home, "12", 1)
	bout.ClockUndo(next + 11_000)
	trip, ok := bout.BoxTrip(next+11_000, id)
	if !ok || trip.Ended || trip.Served.Running || trip.RemainingMs(next+11_000) != 30_000 ||
		trip.StartedInJam != (engine.JamID{Period: 1, Number: 1}) || !trip.StartedBetweenJams {
		t.Fatalf("the sit should stay with no time served and no reference to the undone jam, got %+v", trip)
	}
	bout.StartJam(next + 12_000)
	if trip, _ = bout.BoxTrip(next+22_000, id); trip.RemainingMs(next+22_000) != 20_000 {
		t.Fatalf("the rewound trip should serve from the next jam start, got %+v", trip)
	}
}

func TestUndoingAJamStartRewindsServedTimeButKeepsTrackerActions(t *testing.T) {
	bout := newBout(t, engine.StandardFlatTrackRules())
	next := bout.PlayJams(1, 1_000)
	stopped := bout.StartBoxTrip(next-10_000, engine.Home, "12", 1)
	released := bout.StartBoxTrip(next-9_000, engine.Away, "7", 2)
	bout.StartJam(next)
	bout.Accepts(bout.game.SetBoxTripTimingStopped(next+8_000, stopped, true))
	bout.Accepts(bout.game.AddBoxTripPenalty(next+8_000, stopped))
	bout.Accepts(bout.game.EndBoxTrip(next+5_000+4_000, released))
	bout.ClockUndo(next + 10_000)
	trip, _ := bout.BoxTrip(next+10_000, stopped)
	if trip.Ended || !trip.TimingStopped || trip.Penalties != 2 || trip.Served.Running || trip.RemainingMs(next+10_000) != 60_000 {
		t.Fatalf("undo should drop the 8s served in the undone jam but keep Time Stopped and the added penalty, got %+v", trip)
	}
	trip, _ = bout.BoxTrip(next+10_000, released)
	if !trip.Ended || trip.EndedAtExpiry || trip.RemainingMs(next+10_000) != 60_000 ||
		trip.EndedInJam != (engine.JamID{Period: 1, Number: 1}) || !trip.EndedBetweenJams {
		t.Fatalf("a tracker release stays ended, with its served time rewound and no reference to the undone jam, got %+v", trip)
	}
	bout.StartJam(next + 11_000)
	if trip, _ = bout.BoxTrip(next+21_000, stopped); trip.Served.Running || trip.RemainingMs(next+21_000) != 60_000 {
		t.Fatalf("Time Stopped should hold through the next jam, got %+v", trip)
	}
}

func TestUndoingAJamStartReopensATripThatRanOutDuringThatJam(t *testing.T) {
	bout := newBout(t, engine.StandardFlatTrackRules())
	next := bout.PlayJams(1, 1_000)
	seated := bout.StartBoxTrip(next-10_000, engine.Home, "12", 1)
	bout.StartJam(next)
	during := bout.StartBoxTrip(next+1_000, engine.Away, "7", 1)
	if trip, _ := bout.BoxTrip(next+40_000, seated); !trip.Ended || !trip.EndedAtExpiry {
		t.Fatalf("the trip should have run out at 30s, got %+v", trip)
	}
	bout.ClockUndo(next + 40_000)
	for _, id := range []engine.BoxTripID{seated, during} {
		trip, _ := bout.BoxTrip(next+40_000, id)
		if trip.Ended || trip.EndedAtExpiry || trip.Served.Running || trip.RemainingMs(next+40_000) != 30_000 {
			t.Fatalf("time running out in an undone jam never happened, so trip %d should be open with 30s left, got %+v", id, trip)
		}
	}
}

// JamLine delta: CRG ties a box trip to one fielding, so it has no second open trip for a skater to reconcile.
func TestUndoingAJamStartKeepsTheNewerSitWhenTheSkaterWasReseated(t *testing.T) {
	bout := newBout(t, engine.StandardFlatTrackRules())
	next := bout.PlayJams(1, 1_000)
	first := bout.StartBoxTrip(next-10_000, engine.Home, "12", 1)
	bout.StartJam(next)
	second := bout.StartBoxTrip(next+32_000, engine.Home, "12", 1)
	bout.ClockUndo(next + 35_000)
	open := 0
	for _, trip := range bout.BoxTrips(next + 35_000) {
		if !trip.Ended && trip.SkaterID == "12" {
			open++
		}
	}
	older, _ := bout.BoxTrip(next+35_000, first)
	newer, _ := bout.BoxTrip(next+35_000, second)
	if open != 1 || newer.Ended || newer.Served.Running || newer.RemainingMs(next+35_000) != 30_000 ||
		!older.Ended || older.EndedAtExpiry || older.RemainingMs(next+35_000) != 30_000 || older.EndedInJam != (engine.JamID{Period: 1, Number: 1}) {
		t.Fatalf("the newer sit should be the only open trip, got older %+v newer %+v", older, newer)
	}
}

func TestUndoingAJamEndKeepsBoxTimeRunningFromTheOriginalStart(t *testing.T) {
	bout := newBout(t, engine.StandardFlatTrackRules())
	bout.StartJam(1_000)
	id := bout.StartBoxTrip(2_000, engine.Home, "12", 1)
	bout.EndJam(20_000)
	bout.ClockUndo(25_000)
	trip, _ := bout.BoxTrip(25_000, id)
	if trip.Ended || !trip.Served.Running || trip.RemainingMs(25_000) != 7_000 {
		t.Fatalf("the reopened jam should keep serving box time as if it never ended, got %+v", trip)
	}
	trip, _ = bout.BoxTrip(40_000, id)
	if !trip.Ended || !trip.EndedAtExpiry || trip.EndedBetweenJams || trip.EndedInJam != (engine.JamID{Period: 1, Number: 1}) || trip.Served.BaseMs != 30_000 {
		t.Fatalf("the trip should end at 32s, inside the reopened jam, got %+v", trip)
	}
}

// Ported from CRG ScoreBoard GameImplTests.testJamStartUndoAfterPeriodEnd. JamLine delta: CRG starts that jam early in intermission as jam 6 of the expired period; WFTDA 1.1 ends the period when its clock reaches zero between jams, so JamLine opens period two and undo returns to the closed period.
func TestScoreboardOperatorUndoesAJamStartAfterThePeriodEnded(t *testing.T) {
	rules := engine.StandardFlatTrackRules()
	rules.PeriodDurationMs = 190_000
	bout := newBout(t, rules)
	next := bout.PlayJams(5, 1_000)
	bout.EndPeriod(next)
	closed := bout.State()
	if closed.Phase != engine.PhaseBetweenPeriods || closed.Period != 1 || closed.Jam != 5 || closed.PeriodClock.BaseMs != 0 {
		t.Fatalf("the period should have ended at its expiry, got %+v", closed)
	}
	bout.StartJam(next)
	if state := bout.State(); state.Period != 2 || state.Jam != 1 {
		t.Fatalf("the start should open period two, got %+v", state)
	}
	bout.ClockUndo(next + 1_000)
	if state := bout.State(); state != closed {
		t.Fatalf("undo should return to the closed period, got %+v", state)
	}
	if _, ok := bout.Jam(2, 1).Home().LookupScorecard(); ok {
		t.Fatal("the undone jam must not keep a scorecard")
	}
	if _, ok := bout.Jam(1, 5).Home().LookupScorecard(); !ok {
		t.Fatal("the last jam of the period should keep its scorecard")
	}
}

func TestClockUndoRevertsManualClockAndContinuationEdits(t *testing.T) {
	bout := newBout(t, injuryRules())
	bout.StartJam(1_000)
	bout.EndJam(31_000)
	bout.StartOfficialTimeout(32_000)
	beforePeriod := bout.State()
	bout.SetPeriodClock(33_000, 120_000)
	if got := bout.UndoableTransitions()[0]; got != engine.TransitionSetPeriodClock {
		t.Fatalf("undo label = %v", got)
	}
	bout.SetNextJamClock(34_000, 45_000)
	if got := bout.UndoableTransitions()[0]; got != engine.TransitionSetNextJamClock {
		t.Fatalf("undo label = %v", got)
	}
	bout.MarksInjuryContinuation(35_000, true)
	if got := bout.UndoableTransitions()[0]; got != engine.TransitionSetInjuryContinuation {
		t.Fatalf("undo label = %v", got)
	}
	// Setting continuation clears stale NextJamTimeMs; undoing it restores NextJamTimeMs=45_000.
	bout.ClockUndo(36_000)
	if st := bout.State(); st.InjuryContinuationUpcoming || st.NextJamTimeMs != 45_000 {
		t.Fatalf("undoing continuation should restore NextJamTimeMs, got %+v", st)
	}
	bout.ClockUndo(37_000)
	if st := bout.State(); st.NextJamTimeMs != 0 || st.PeriodClock.BaseMs != 120_000 {
		t.Fatalf("undoing SetNextJamClock should clear NextJamTimeMs, got %+v", st)
	}
	bout.ClockUndo(38_000)
	if st := bout.State(); st != beforePeriod {
		t.Fatalf("undoing SetPeriodClock should restore period clock, got %+v", st)
	}
}

// Story: WFTDA §4.4.1 ClockUndo(StartJam) reopening expired Jam 1 Blockers keeps <= 2 seated Blockers per team by queuing Jam 2 overflow Blockers.
func TestClockUndoReopenedExpiredBlockersRespectsTwoSeatCap(t *testing.T) {
	bout := newBout(t, engine.StandardFlatTrackRules())
	jam1 := engine.JamID{Period: 1, Number: 1}
	bout.Accepts(bout.game.SetJamLineup(jam1, engine.Home, "h-a", "h-b", []string{"h-c", "h-d", "h-e"}))
	bout.StartJam(1_000)

	b1 := bout.StartBoxTrip(2_000, engine.Home, "h-b", 1)
	b2 := bout.StartBoxTrip(2_000, engine.Home, "h-c", 1)
	b3 := bout.StartBoxTrip(3_000, engine.Home, "h-d", 1)
	if t3, _ := bout.BoxTrip(3_000, b3); !t3.InQueue {
		t.Fatalf("3rd Blocker must queue, got %+v", t3)
	}

	bout.EndJam(12_000)
	jam2 := engine.JamID{Period: 1, Number: 2}
	bout.Accepts(bout.game.SetJamLineup(jam2, engine.Home, "h-a", "h-b", []string{"h-c", "h-d", "h-e"}))
	bout.StartJam(42_000)

	// By 63s, b1 and b2 have expired (promoted b3), leaving a seat for b4.
	b4 := bout.StartBoxTrip(63_000, engine.Home, "h-e", 1)
	if t4, _ := bout.BoxTrip(63_000, b4); t4.InQueue {
		t.Fatalf("b4 should seat once b1 and b2 expired, got %+v", t4)
	}

	bout.ClockUndo(65_000)
	trips := bout.BoxTrips(65_000)
	seated := 0
	for _, tr := range trips {
		if !tr.Ended && tr.Team == engine.Home && tr.Role != engine.RoleJammer && !tr.InQueue {
			seated++
		}
	}
	if seated > 2 {
		t.Fatalf("ClockUndo must preserve <= 2 seated Blockers, got %d (%+v)", seated, trips)
	}
	t1, _ := bout.BoxTrip(65_000, b1)
	t2, _ := bout.BoxTrip(65_000, b2)
	t3, _ := bout.BoxTrip(65_000, b3)
	t4, _ := bout.BoxTrip(65_000, b4)
	if t1.Ended || t1.InQueue || t2.Ended || t2.InQueue || !t3.InQueue || !t4.InQueue {
		t.Fatalf("b1 and b2 must reopen seated while b3 and overflow b4 stay queued, got b1=%+v b2=%+v b3=%+v b4=%+v", t1, t2, t3, t4)
	}
}
