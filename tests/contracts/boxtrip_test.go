package contracts

import (
	"encoding/json"
	"errors"
	"math"
	"reflect"
	"testing"

	"jamline/internal/engine"
)

func TestBoxOverridesSurviveClockUndo(t *testing.T) {
	g := newGame(t, engine.StandardFlatTrackRules())
	must(t, g.StartJam(1000))
	for _, sk := range []string{"a", "b", "c"} {
		_, err := g.StartBoxTrip(1000, engine.Home, sk, 1)
		must(t, err)
	}
	must(t, g.ForceSeatBoxTrip(2000, 3))
	must(t, g.SetBoxTripStanding(3000, 1, true))
	must(t, g.SetBoxTripTimingStopped(4000, 1, false))
	must(t, g.SetBoxTripRole(5000, 2, engine.RoleJammer))
	must(t, g.EndJam(6000))
	data, err := g.MarshalSnapshot()
	must(t, err)
	g, err = engine.UnmarshalSnapshot(g.Rules(), data)
	must(t, err)
	must(t, g.ClockUndo(7000))
	trips := g.BoxTrips(7000)
	if trips[0].TimingStopped || trips[0].RemainingMs(7000) != 25000 || trips[1].Role != engine.RoleJammer || trips[1].RemainingMs(7000) != 24000 || trips[2].InQueue || trips[2].RemainingMs(7000) != 25000 {
		t.Fatalf("lost box override: %+v", trips)
	}
	must(t, g.SetBoxTripRole(8000, 2, engine.RoleBlocker))
	must(t, g.AddBoxTripPenalty(33000, 2))
	must(t, g.EndJam(34000))
	must(t, g.ClockUndo(35000))
	if b, _ := g.BoxTrip(35000, 2); b.Ended || b.EndedAtExpiry || b.RemainingMs(35000) != 28000 || b.Role != engine.RoleBlocker {
		t.Fatalf("extension must resume from Done: %+v", b)
	}
}

func TestForceSeatSoleBlockerAndRejectDuplicateReopen(t *testing.T) {
	g := newGame(t, engine.StandardFlatTrackRules())
	must(t, g.SetJamLineup(g.NextJamID(), engine.Home, "j", "", []string{"b"}))
	must(t, g.StartJam(0))
	id, err := g.StartBoxTrip(0, engine.Home, "b", 1)
	must(t, err)
	must(t, g.ForceSeatBoxTrip(1000, id))
	_, err = g.StartBoxTrip(32000, engine.Home, "b", 1)
	must(t, err)
	if err = g.AddBoxTripPenalty(33000, id); !errors.Is(err, engine.ErrSkaterAlreadyInBox) {
		t.Fatalf("duplicate reopen: %v", err)
	}
}

func TestSoloJammerIsACueNotAWhistle(t *testing.T) {
	g := newGame(t, engine.StandardFlatTrackRules())
	must(t, g.SetJamLineup(g.NextJamID(), engine.Away, "aJ", "", []string{"aB"}))
	must(t, g.StartJam(1000))
	must(t, g.RemoveSkaterFromPlay(2000, engine.Away, "aJ", "safety"))
	_, err := g.StartBoxTripWithRole(3000, engine.Home, "hJ", 1, engine.RoleJammer)
	must(t, err)
	if s := g.State(); !s.NoOpposingJammer || !s.JamClock.Running || s.Phase != engine.PhaseJam {
		t.Fatalf("PBT must only cue SBO: %+v", s)
	}
	must(t, g.EndJam(4000))
}

// Ported from CRG ScoreBoard BoxTripImplTests.testStartStopTimer.
func TestPenaltyBoxTimerRunsOnlyDuringJams(t *testing.T) {
	game := newGame(t, engine.StandardFlatTrackRules())
	next := playJams(t, game, 1, 1_000)
	id, err := game.StartBoxTrip(next-10_000, engine.Home, "", 1)
	must(t, err)
	trip, _ := game.BoxTrip(next, id)
	if trip.Served.Running || trip.RemainingMs(next) != 30_000 {
		t.Fatalf("a trip seated between jams should wait for the jam, got %+v", trip)
	}
	must(t, game.StartJam(next))
	if trip, _ = game.BoxTrip(next, id); !trip.Served.Running {
		t.Fatal("the box timer should start with the jam")
	}
	must(t, game.EndJam(next+5_000))
	if trip, _ = game.BoxTrip(next+20_000, id); trip.Served.Running || trip.RemainingMs(next+20_000) != 25_000 {
		t.Fatalf("the box timer should carry 25s over to the next jam, got %+v", trip)
	}
	next += 35_000
	must(t, game.StartJam(next))
	must(t, game.SetBoxTripTimingStopped(next+1_000, id, true))
	if trip, _ = game.BoxTrip(next+1_000, id); trip.Served.Running {
		t.Fatal("stopping the timing should pause the box timer")
	}
	must(t, game.SetBoxTripTimingStopped(next+2_000, id, false))
	if trip, _ = game.BoxTrip(next+2_000, id); !trip.Served.Running {
		t.Fatal("resuming the timing during a jam should restart the box timer")
	}
	must(t, game.SetBoxTripTimingStopped(next+3_000, id, true))
	must(t, game.EndJam(next+4_000))
	next += 34_000
	must(t, game.StartJam(next))
	if trip, _ = game.BoxTrip(next, id); trip.Served.Running {
		t.Fatal("a stopped box timer should stay paused through the next jam")
	}
	must(t, game.EndJam(next+1_000))
	must(t, game.SetBoxTripTimingStopped(next+2_000, id, false))
	if trip, _ = game.BoxTrip(next+2_000, id); trip.Served.Running {
		t.Fatal("resuming between jams should wait for the next jam")
	}
	must(t, game.StartJam(next+31_000))
	if trip, _ = game.BoxTrip(next+31_000, id); !trip.Served.Running || trip.RemainingMs(next+31_000) != 23_000 {
		t.Fatalf("the box timer should resume with the jam, got %+v", trip)
	}
}

// Ported from CRG ScoreBoard BoxTripImplTests.testStartDuringJam.
func TestPenaltyBoxTimerStartsImmediatelyDuringAJam(t *testing.T) {
	game := newGame(t, engine.StandardFlatTrackRules())
	must(t, game.StartJam(1_000))
	id, err := game.StartBoxTrip(2_000, engine.Away, "7", 1)
	must(t, err)
	trip, _ := game.BoxTrip(12_000, id)
	if !trip.Served.Running || trip.RemainingMs(12_000) != 20_000 || trip.StartedBetweenJams || trip.StartedInJam != (engine.JamID{Period: 1, Number: 1}) {
		t.Fatalf("unexpected box trip seated during a jam: %+v", trip)
	}
}

// Ported from CRG ScoreBoard BoxTripImplTests.testAssignFieldingAndPenalties and testStartWithPenalties.
func TestPenaltyBoxTimeFollowsThePenaltyCount(t *testing.T) {
	game := newGame(t, engine.StandardFlatTrackRules())
	next := playJams(t, game, 1, 1_000)
	id, err := game.StartBoxTrip(next-10_000, engine.Home, "12", 1)
	must(t, err)
	remaining := func(now int64) (int64, int64) {
		trip, _ := game.BoxTrip(now, id)
		return trip.DurationMs, trip.RemainingMs(now)
	}
	must(t, game.AddBoxTripPenalty(next-9_000, id))
	if d, r := remaining(next); d != 60_000 || r != 60_000 {
		t.Fatalf("second penalty: %d/%d", d, r)
	}
	must(t, game.RemoveBoxTripPenalty(next-8_000, id))
	if d, r := remaining(next); d != 30_000 || r != 30_000 {
		t.Fatalf("removed penalty: %d/%d", d, r)
	}
	must(t, game.StartJam(next))
	must(t, game.AddBoxTripPenalty(next+5_000, id))
	if d, r := remaining(next + 5_000); d != 60_000 || r != 55_000 {
		t.Fatalf("penalty added mid-trip: %d/%d", d, r)
	}
	if _, r := remaining(next + 35_000); r != 25_000 {
		t.Fatalf("after 35s served: %d", r)
	}
	must(t, game.RemoveBoxTripPenalty(next+35_000, id))
	if d, r := remaining(next + 35_000); d != 30_000 || r != 0 {
		t.Fatalf("overserved trip: %d/%d", d, r)
	}
	// JamLine delta: CRG ends the trip here too, but un-ends it and counts the overserved time when a penalty is re-added. JamLine keeps the trip closed, so the tracker seats a new trip.
	trip, _ := game.BoxTrip(next+40_000, id)
	if !trip.Ended || trip.EndedAtExpiry || trip.EndedBetweenJams || trip.Served.Running || trip.Served.BaseMs != 35_000 {
		t.Fatalf("removing the penalty that left no time should end the trip and keep the overserved time, got %+v", trip)
	}
	if err := game.AddBoxTripPenalty(next+40_000, id); !errors.Is(err, engine.ErrBoxTripEnded) {
		t.Fatalf("a penalty cannot be re-added to a trip that ended, got %v", err)
	}
	two, err := game.StartBoxTrip(next+42_000, engine.Away, "3", 2)
	must(t, err)
	if trip, _ := game.BoxTrip(next+42_000, two); trip.DurationMs != 60_000 {
		t.Fatalf("a trip seated with two penalties should last 60s, got %+v", trip)
	}
	must(t, game.RemoveBoxTripPenalty(next+43_000, two))
	if err := game.RemoveBoxTripPenalty(next+43_000, two); !errors.Is(err, engine.ErrInvalidPenaltyCount) {
		t.Fatalf("a box trip serves at least one penalty, got %v", err)
	}
}

// Mirrors CRG BoxTripImpl, which ends a trip the moment its clock reaches the end during a jam (WFTDA 4.4 "Done"). A carry-over with time left still pauses between jams.
func TestPenaltyBoxTimerCarriesOverAndEndsWhenTimeRunsOut(t *testing.T) {
	game := newGame(t, engine.StandardFlatTrackRules())
	jam2 := engine.JamID{Period: 1, Number: 2}
	must(t, game.StartJam(1_000))
	id, err := game.StartBoxTrip(101_000, engine.Home, "12", 1)
	must(t, err)
	must(t, game.EndJam(111_000))
	encoded, err := json.Marshal(game.BoxTrips(140_000)[0].Served)
	must(t, err)
	var anchor engine.ClockAnchor
	must(t, json.Unmarshal(encoded, &anchor))
	if served := anchor.ComputeDisplayMs(140_000); served != 10_000 {
		t.Fatalf("a spectator should read 20s left from the anchor between jams, served %d", served)
	}
	must(t, game.StartJam(141_000))
	trip, _ := game.BoxTrip(151_000, id)
	if trip.Ended || !trip.Served.Running || trip.RemainingMs(151_000) != 10_000 {
		t.Fatalf("carried-over time should resume with the next jam, got %+v", trip)
	}
	ended := func(trip engine.BoxTrip) bool {
		return trip.Ended && trip.EndedAtExpiry && !trip.EndedBetweenJams && trip.EndedInJam == jam2 &&
			!trip.Served.Running && trip.Served.BaseMs == 30_000
	}
	if trip, _ = game.BoxTrip(165_000, id); !ended(trip) {
		t.Fatalf("a read after the time ran out should show the trip ended at its expiry, not a clock running past zero, got %+v", trip)
	}
	if err := game.EndBoxTrip(166_000, id); !errors.Is(err, engine.ErrBoxTripEnded) {
		t.Fatalf("the trip already ended when its time ran out, got %v", err)
	}
	must(t, game.EndJam(171_000))
	if trip, _ = game.BoxTrip(171_000, id); !ended(trip) {
		t.Fatalf("the trip should stay ended in the jam where its time ran out, got %+v", trip)
	}
	must(t, game.StartJam(201_000))
	if trip, _ = game.BoxTrip(201_000, id); !ended(trip) {
		t.Fatalf("the next jam start must not release the trip a second time, got %+v", trip)
	}
	must(t, game.ClockUndo(202_000))
	must(t, game.ClockUndo(203_000))
	if trip, _ = game.BoxTrip(203_000, id); !ended(trip) {
		t.Fatalf("undoing the jam end resumes jam 2 with its original start, so the trip still expired at 161s, got %+v", trip)
	}
}

func TestPenaltyBoxTripEndsDuringTheJamWhenTimeRunsOutBeforeTheJamEnds(t *testing.T) {
	game := newGame(t, engine.StandardFlatTrackRules())
	jam1 := engine.JamID{Period: 1, Number: 1}
	must(t, game.StartJam(0))
	id, err := game.StartBoxTrip(2_000, engine.Home, "12", 1)
	must(t, err)
	must(t, game.EndJam(60_000))
	trip, _ := game.BoxTrip(60_000, id)
	if !trip.Ended || !trip.EndedAtExpiry || trip.EndedBetweenJams || trip.EndedInJam != jam1 || trip.Served.Running || trip.Served.BaseMs != 30_000 {
		t.Fatalf("a trip whose time ran out mid-jam should end in that jam with 30s served, got %+v", trip)
	}
	must(t, game.StartJam(90_000))
	if after, _ := game.BoxTrip(95_000, id); !reflect.DeepEqual(after, trip) {
		t.Fatalf("the next jam start must not touch an expired trip, got %+v", after)
	}
}

func TestPenaltyBoxTrackerEndsATrip(t *testing.T) {
	game := newGame(t, engine.StandardFlatTrackRules())
	must(t, game.StartJam(1_000))
	id, err := game.StartBoxTrip(2_000, engine.Home, "12", 1)
	must(t, err)
	if _, err := game.StartBoxTrip(3_000, engine.Home, "12", 1); !errors.Is(err, engine.ErrSkaterAlreadyInBox) {
		t.Fatalf("a skater has one open box trip, got %v", err)
	}
	// The tracker can release early, e.g. both jammers seated (WFTDA 4.4).
	must(t, game.EndBoxTrip(22_000, id))
	trip, _ := game.BoxTrip(40_000, id)
	if !trip.Ended || trip.EndedAtExpiry || trip.Served.Running || trip.RemainingMs(40_000) != 10_000 || trip.EndedBetweenJams ||
		trip.EndedInJam != (engine.JamID{Period: 1, Number: 1}) {
		t.Fatalf("unexpected ended trip: %+v", trip)
	}
	if err := game.AddBoxTripPenalty(33_000, id); !errors.Is(err, engine.ErrBoxTripEnded) {
		t.Fatalf("an ended trip is closed to changes, got %v", err)
	}
	if _, err := game.StartBoxTrip(34_000, engine.Home, "12", 1); err != nil {
		t.Fatalf("the skater can be seated again after release, got %v", err)
	}
	if _, err := game.StartBoxTrip(35_000, engine.TeamSide(9), "1", 1); !errors.Is(err, engine.ErrUnknownTeam) {
		t.Fatalf("unknown team should fail, got %v", err)
	}
}

// Ported from CRG ScoreBoard BoxTripImplTests.testBaseCase: seated during jam 2 (CRG "-"), carried over, and released by the tracker during jam 3 (CRG "$"). CRG reads these marks from the skater's fieldings; JamLine records the jams on the trip.
func TestPenaltyBoxTripSeatedInOneJamEndsInTheNext(t *testing.T) {
	game := newGame(t, engine.StandardFlatTrackRules())
	next := playJams(t, game, 1, 1_000)
	must(t, game.StartJam(next))
	id, err := game.StartBoxTrip(next+5_000, engine.Home, "12", 1)
	must(t, err)
	must(t, game.EndJam(next+15_000))
	must(t, game.StartJam(next+45_000))
	must(t, game.EndBoxTrip(next+50_000, id))
	must(t, game.EndJam(next+55_000))
	trip, _ := game.BoxTrip(next+55_000, id)
	if trip.StartedInJam != (engine.JamID{Period: 1, Number: 2}) || trip.StartedBetweenJams || !trip.Ended || trip.EndedAtExpiry ||
		trip.EndedInJam != (engine.JamID{Period: 1, Number: 3}) || trip.EndedBetweenJams || trip.Served.BaseMs != 15_000 {
		t.Fatalf("the trip should start in jam 2 and end in jam 3, got %+v", trip)
	}
}

func TestPenaltyBoxEnforcesPhaseTimestampClampingAndOverflowBoundaries(t *testing.T) {
	game := newGame(t, shortPeriodRules())
	must(t, game.StartJam(1_000))
	// JamClock expires at 121_000, but EndJam has not been called yet.
	id, err := game.StartBoxTrip(130_000, engine.Home, "12", 2)
	must(t, err)
	trip, _ := game.BoxTrip(140_000, id)
	if trip.Served.Running || !trip.StartedBetweenJams || trip.RemainingMs(140_000) != 60_000 {
		t.Fatalf("trip started after JamClock expiry must not tick live, got %+v", trip)
	}
	must(t, game.SetBoxTripTimingStopped(145_000, id, true))
	must(t, game.SetBoxTripTimingStopped(146_000, id, false))
	if trip, _ = game.BoxTrip(146_000, id); trip.Served.Running || trip.RemainingMs(146_000) != 60_000 {
		t.Fatalf("unstopping after JamClock expiry must wait for next jam, got %+v", trip)
	}
	// Stale timestamp rejections on box mutators (ENG-E01).
	if _, err := game.StartBoxTrip(145_999, engine.Away, "3", 1); !errors.Is(err, engine.ErrStaleTransition) {
		t.Fatalf("stale StartBoxTrip should fail, got %v", err)
	}
	if err := game.AddBoxTripPenalty(145_999, id); !errors.Is(err, engine.ErrStaleTransition) {
		t.Fatalf("stale AddBoxTripPenalty should fail, got %v", err)
	}
	if err := game.SetBoxTripTimingStopped(145_999, id, true); !errors.Is(err, engine.ErrStaleTransition) {
		t.Fatalf("stale SetBoxTripTimingStopped should fail, got %v", err)
	}
	if err := game.EndBoxTrip(145_999, id); !errors.Is(err, engine.ErrStaleTransition) {
		t.Fatalf("stale EndBoxTrip should fail, got %v", err)
	}
	// Overflow guard (ENG-E07).
	overflowCount := int(math.MaxInt64/engine.StandardFlatTrackRules().PenaltyDurationMs) + 1
	if _, err := game.StartBoxTrip(147_000, engine.Away, "3", overflowCount); !errors.Is(err, engine.ErrInvalidPenaltyCount) {
		t.Fatalf("overflow penalty count should fail, got %v", err)
	}
	must(t, game.EndJam(148_000))
	if state := game.State(); state.Phase != engine.PhaseBetweenPeriods {
		t.Fatalf("expected PhaseBetweenPeriods, got %+v", state)
	}
	// Allowed in PhaseBetweenPeriods (WFTDA 4.4 halftime reporting).
	if _, err := game.StartBoxTrip(149_000, engine.Away, "4", 1); err != nil {
		t.Fatalf("box trip between periods should succeed, got %v", err)
	}
	must(t, game.StartJam(180_000))
	// Check read capping after JamClock expires mid-trip before EndJam.
	lateID, err := game.StartBoxTrip(280_000, engine.Away, "9", 1)
	must(t, err)
	// JamClock expires at 300_000 (20s served); reading at 320_000 must still cap at 20s served (10s remaining).
	lateTrip, _ := game.BoxTrip(320_000, lateID)
	if lateTrip.Served.Running || lateTrip.RemainingMs(320_000) != 10_000 {
		t.Fatalf("read copy after JamClock expiry must clamp at 20s served, got %+v", lateTrip)
	}
	must(t, game.EndJam(321_000))
	if state := game.State(); state.Phase != engine.PhaseRegulationEnded {
		t.Fatalf("expected PhaseRegulationEnded, got %+v", state)
	}
	if _, err := game.StartBoxTrip(322_000, engine.Home, "8", 1); err != nil {
		t.Fatalf("box trip in PhaseRegulationEnded should succeed for post-game cleanup, got %v", err)
	}
}
