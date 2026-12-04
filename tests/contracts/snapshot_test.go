package contracts

import (
	"bytes"
	"reflect"
	"testing"

	"jamline/internal/engine"
)

// Story: the api Lambda restores a bout from its latest checkpoint instead of replaying the whole night; the restored game
// is indistinguishable from the live one, including the box, penalties, rosters, and the undo stack.
func TestCheckpointRestoresAnIndistinguishableGame(t *testing.T) {
	rules := engine.StandardFlatTrackRules()
	live := newGame(t, rules)
	for _, side := range []engine.TeamSide{engine.Home, engine.Away} {
		var roster []engine.Skater
		for _, n := range []string{"1", "2", "3", "4", "5", "6", "7", "8"} {
			roster = append(roster, engine.Skater{ID: n, Number: n, Captain: n == "1"})
		}
		must(t, live.SetTeamRoster(side, roster))
	}
	must(t, live.StartJam(1_000))
	jam := engine.JamID{Period: 1, Number: live.State().Jam}
	must(t, live.SetJamLineup(jam, engine.Home, "1", "2", []string{"3", "4", "5"}))
	_, err := live.RecordPenalty(2_000, engine.Home, "3", "X", jam, false)
	must(t, err)
	_, err = live.StartBoxTrip(3_000, engine.Home, "3", 1)
	must(t, err)
	recordScoringTrip(t, live, jam, engine.Away, 4)
	must(t, live.EndJam(11_000))

	data, err := live.MarshalSnapshot()
	must(t, err)
	restored, err := engine.UnmarshalSnapshot(rules, data)
	must(t, err)
	again, err := restored.MarshalSnapshot()
	must(t, err)
	if !bytes.Equal(data, again) {
		t.Fatal("a restored checkpoint should re-encode byte for byte")
	}

	for _, g := range []*engine.Game{live, restored} {
		must(t, g.StartJam(41_000))
		must(t, g.ClockUndo(42_000))
		must(t, g.StartJam(43_000))
	}
	if live.State() != restored.State() || live.Score() != restored.Score() ||
		!reflect.DeepEqual(live.BoxTrips(50_000), restored.BoxTrips(50_000)) ||
		!reflect.DeepEqual(live.SkaterPenalties(engine.Home), restored.SkaterPenalties(engine.Home)) ||
		!reflect.DeepEqual(live.UndoableTransitions(), restored.UndoableTransitions()) {
		t.Fatalf("the restored game should evolve identically\nlive     %+v\nrestored %+v", live.State(), restored.State())
	}
	if _, err := engine.UnmarshalSnapshot(rules, []byte(`{"version":999}`)); err == nil {
		t.Fatal("an unknown checkpoint version must be refused so replay falls back to the event log")
	}
}
