package contracts

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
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
		t.Fatal("an unknown checkpoint version must be refused rather than misread")
	}
}

// Story: compact EngineJSON omits zero-value box-trip fields and static undo metadata while preserving current and
// historical box trips, roster corrections, eligibility changes, and 5 consecutive clock undos across save and reload.
func TestCompactSnapshotPreservesBoxTripsRosterEligibilityAndConsecutiveUndos(t *testing.T) {
	rules := engine.StandardFlatTrackRules()
	live := newGame(t, rules)
	for _, side := range []engine.TeamSide{engine.Home, engine.Away} {
		roster := make([]engine.Skater, 0, 10)
		for _, n := range []string{"1", "2", "3", "4", "5", "6", "7", "8", "9", "10"} {
			roster = append(roster, engine.Skater{ID: n, Number: n, Name: "Skater " + n, Captain: n == "1", Alternate: n == "2"})
		}
		must(t, live.SetTeamRoster(side, roster))
	}

	// Jam 1: record an ended historical box trip, an unrostered injury, and a FoulOut/Expelled eligibility change.
	must(t, live.StartJam(1_000))
	j1 := engine.JamID{Period: 1, Number: 1}
	must(t, live.SetJamLineup(j1, engine.Home, "1", "2", []string{"3", "4", "5"}))
	must(t, live.SetJamLineup(j1, engine.Away, "1", "2", []string{"3", "4", "5"}))
	_, err := live.RecordPenalty(2_000, engine.Home, "3", "X", j1, false)
	must(t, err)
	trip1, err := live.StartBoxTrip(3_000, engine.Home, "3", 1)
	must(t, err)
	must(t, live.EndBoxTrip(25_000, trip1))
	must(t, live.RemoveSkaterFromPlay(36_000, engine.Away, "8", "expulsion"))
	must(t, live.RemoveSkaterFromPlay(37_000, engine.Away, "9", "safety"))
	must(t, live.RecordSkaterInjury(38_000, j1, engine.Home, "UNROSTERED-99", true))
	must(t, live.EndJam(38_000))

	// Roster correction between jams: rename/renumber skater "6" and verify it survives save/reload and ClockUndo.
	correctedHome := live.TeamRoster(engine.Home)
	correctedHome[5].Number = "66"
	correctedHome[5].Name = "Renamed Six"
	must(t, live.SetTeamRoster(engine.Home, correctedHome))

	// Jam 2: open seated + queued overflow blockers, Jammer swap shortening, and a rostered skater injury.
	must(t, live.StartJam(70_000))
	j2 := engine.JamID{Period: 1, Number: 2}
	must(t, live.SetJamLineup(j2, engine.Home, "1", "2", []string{"3", "4", "5"}))
	must(t, live.SetJamLineup(j2, engine.Away, "1", "2", []string{"3", "4", "5"}))
	_, err = live.StartBoxTrip(72_000, engine.Home, "3", 1)
	must(t, err)
	_, err = live.StartBoxTrip(73_000, engine.Home, "4", 1)
	must(t, err)
	_, err = live.StartBoxTrip(74_000, engine.Home, "5", 1) // queued overflow blocker
	must(t, err)
	_, err = live.StartBoxTrip(75_000, engine.Home, "1", 1) // home jammer
	must(t, err)
	_, err = live.StartBoxTrip(78_000, engine.Away, "1", 1) // away jammer triggers shortening/swap
	must(t, err)
	must(t, live.RecordSkaterInjury(80_000, j2, engine.Home, "6", true))
	must(t, live.EndJam(80_000))
	must(t, live.StartOfficialTimeout(90_000))
	must(t, live.EndTimeout(92_000))
	must(t, live.StartJam(120_000))
	must(t, live.EndJam(140_000))

	data, err := live.MarshalSnapshot()
	must(t, err)
	assertCompactSnapshotEncoding(t, data)

	restored, err := engine.UnmarshalSnapshot(rules, data)
	must(t, err)
	again, err := restored.MarshalSnapshot()
	must(t, err)
	if !bytes.Equal(data, again) {
		t.Fatal("compact snapshot must re-encode byte for byte after reload")
	}

	// Pop all 5 undo slots consecutively on both live and restored games and verify identical evolution at every step.
	undoAt := int64(145_000)
	for step := range 5 {
		undoAt += 1_000
		must(t, live.ClockUndo(undoAt))
		must(t, restored.ClockUndo(undoAt))
		assertGamesMatch(t, live, restored, undoAt, step+1)
	}
	if err := restored.ClockUndo(undoAt + 1_000); err != engine.ErrNothingToUndo {
		t.Fatalf("expected ErrNothingToUndo after popping all 5 slots, got %v", err)
	}
	liveAfter, err := live.MarshalSnapshot()
	must(t, err)
	restoredAfter, err := restored.MarshalSnapshot()
	must(t, err)
	if !bytes.Equal(liveAfter, restoredAfter) {
		t.Fatal("live and restored snapshots must remain byte-for-byte identical after 5 consecutive undos")
	}
	// Roster correction, non-injury eligibility removals, and unrostered injury state must survive reload + 5 undos.
	homeRoster := restored.TeamRoster(engine.Home)
	if homeRoster[5].Number != "66" || homeRoster[5].Name != "Renamed Six" {
		t.Fatalf("roster correction must survive save/reload and consecutive undos, got %+v", homeRoster[5])
	}
	homeRoster = append(homeRoster, engine.Skater{ID: "UNROSTERED-99", Number: "99", Name: "Unrostered"})
	must(t, restored.SetTeamRoster(engine.Home, homeRoster))
	if got := restored.TeamRoster(engine.Home); got[len(got)-1].InjurySitOut != 3 {
		t.Fatalf("unrostered injury sit-out must survive save/reload and consecutive undos, got %+v", got[len(got)-1])
	}
	awayRoster := restored.TeamRoster(engine.Away)
	if !awayRoster[7].Expelled || !awayRoster[8].SafetyRemoved {
		t.Fatalf("expelled and safety-removed eligibility flags must survive consecutive undos, got %+v %+v", awayRoster[7], awayRoster[8])
	}
}

func assertCompactSnapshotEncoding(t *testing.T, data []byte) {
	t.Helper()
	var top struct {
		Version  int               `json:"version"`
		BoxTrips []json.RawMessage `json:"box_trips"`
		Undo     json.RawMessage   `json:"undo"`
	}
	must(t, json.Unmarshal(data, &top))
	if top.Version != 1 {
		t.Fatalf("expected snapshot version 1 for mixed-version compatibility, got %d", top.Version)
	}
	if len(top.BoxTrips) == 0 {
		t.Fatal("expected box_trips in snapshot")
	}
	if strings.Contains(string(top.BoxTrips[0]), `"shortened_to_ms"`) || strings.Contains(string(top.BoxTrips[0]), `"manual_stop"`) {
		t.Fatalf("zero-value box-trip fields should be omitted, got %s", top.BoxTrips[0])
	}
	undoBytes := string(top.Undo)
	if strings.Contains(undoBytes, `"Skater 1"`) || strings.Contains(undoBytes, `"Renamed Six"`) {
		t.Fatalf("static roster metadata must be omitted from undo ring: %s", undoBytes)
	}
	if strings.Contains(undoBytes, `"started_in_jam"`) || strings.Contains(undoBytes, `"penalty_codes"`) {
		t.Fatalf("non-undo box-trip fields must be omitted from undo ring: %s", undoBytes)
	}
}

func assertGamesMatch(t *testing.T, live, restored *engine.Game, atMs int64, undoStep int) {
	t.Helper()
	if live.State() != restored.State() || live.Score() != restored.Score() {
		t.Fatalf("undo step %d: state/score mismatch\nlive:     %+v %+v\nrestored: %+v %+v",
			undoStep, live.State(), live.Score(), restored.State(), restored.Score())
	}
	if !reflect.DeepEqual(live.BoxTrips(atMs), restored.BoxTrips(atMs)) {
		t.Fatalf("undo step %d: box trips mismatch\nlive:     %+v\nrestored: %+v",
			undoStep, live.BoxTrips(atMs), restored.BoxTrips(atMs))
	}
	for _, side := range []engine.TeamSide{engine.Home, engine.Away} {
		if !reflect.DeepEqual(live.TeamRoster(side), restored.TeamRoster(side)) {
			t.Fatalf("undo step %d: team %d roster mismatch", undoStep, side)
		}
		if !reflect.DeepEqual(live.SkaterPenalties(side), restored.SkaterPenalties(side)) {
			t.Fatalf("undo step %d: team %d penalties mismatch", undoStep, side)
		}
	}
	if !reflect.DeepEqual(live.UndoableTransitions(), restored.UndoableTransitions()) {
		t.Fatalf("undo step %d: undo transitions mismatch: live=%v restored=%v",
			undoStep, live.UndoableTransitions(), restored.UndoableTransitions())
	}
}

// Story: snapshots written before compaction still load cleanly, and compact snapshots stay readable by older binaries
// during a rolling deployment or rollback.
func TestSnapshotMixedVersionCompatibility(t *testing.T) {
	rules := engine.StandardFlatTrackRules()

	// 1. Old -> New: pre-compaction v1 snapshot with real PascalCase GameState keys, explicit zero-value box-trip fields, full rosters, and full undo ring.
	legacyJSON := `{
		"version": 1,
		"state": {
			"Phase": "lineup",
			"Period": 1,
			"Jam": 1,
			"PeriodClock": {"running": true, "base_ms": 1800000, "started_at_server_ms": 1000, "max_ms": 1800000, "count_down": true},
			"JamClock": {"running": false, "base_ms": 110000, "started_at_server_ms": 0, "max_ms": 120000, "count_down": true},
			"LineupClock": {"running": true, "base_ms": 0, "started_at_server_ms": 11000, "max_ms": 30000, "count_down": false},
			"TimeoutClock": {"running": false, "base_ms": 0, "started_at_server_ms": 0, "max_ms": 0, "count_down": false},
			"Teams": [{"TimeoutsLeft": 3, "ReviewsLeft": 1}, {"TimeoutsLeft": 2, "ReviewsLeft": 1}]
		},
		"last_command_ms": 11000,
		"last_jam_ended_at_ms": 11000,
		"timeout_ended_at_ms": 0,
		"overtime_lineup_started_at_ms": 0,
		"short_period_at_jam_end": false,
		"period_end_declined": false,
		"period_status": 0,
		"lineup_elapsed_ms": 0,
		"jam_scores": [{"id": {"Period": 1, "Number": 1}, "teams": [{"StarPassTrip": 0, "Trips": [{"BeforeStarPass": 4, "AfterStarPass": 0}], "FirstTrip": 1, "ImmediateScoring": false, "Lead": true, "Lost": false, "Calloff": false, "Injury": false}, {"StarPassTrip": 0, "Trips": null, "FirstTrip": 1, "ImmediateScoring": false, "Lead": false, "Lost": false, "Calloff": false, "Injury": false}], "overtime": false}],
		"team_points": [4, 0],
		"previous_jam_id": {"Period": 0, "Number": 0},
		"box_trips": [{
			"id": 1, "team": 1, "skater_id": "3", "role": "blocker", "penalties": 1, "penalty_codes": ["X"],
			"duration_ms": 30000, "shortened_to_ms": 0,
			"served": {"running": false, "base_ms": 8000, "started_at_server_ms": 0, "max_ms": 0, "count_down": false},
			"timing_stopped": false, "in_queue": false, "standing": false, "removed_from_play": false,
			"standing_beside_box": false, "ended": false, "started_in_jam": {"Period": 1, "Number": 1},
			"started_between_jams": false, "ended_in_jam": {"Period": 0, "Number": 0}, "ended_between_jams": false,
			"ended_at_expiry": false, "manual_stop": false, "standing_violation": false, "shortened": false,
			"waived_ms": 0, "extra_waived_ms": 0, "ended_by_swap": false
		}],
		"rosters": [[{"id": "3", "number": "3", "name": "Blocker 3", "injury_recorded_jam": {"Period": 0, "Number": 0}}], null],
		"unrostered": [null, null],
		"penalties": [[{"ID": 1, "Team": 1, "SkaterID": "3", "Code": "X", "Jam": {"Period": 1, "Number": 1}, "Role": "blocker", "CaptainServed": false, "BoxTripID": 1}], null],
		"next_penalty_id": 1,
		"undo": {
			"head": 1,
			"size": 1,
			"ring": [
				{"transition": "", "state": {}, "rosters": [null, null], "unrostered": [null, null]},
				{
					"transition": "end_jam",
					"state": {
						"Phase": "jam", "Period": 1, "Jam": 1,
						"PeriodClock": {"running": true, "base_ms": 1800000, "started_at_server_ms": 1000, "max_ms": 1800000, "count_down": true},
						"JamClock": {"running": true, "base_ms": 120000, "started_at_server_ms": 1000, "max_ms": 120000, "count_down": true},
						"LineupClock": {"running": false, "base_ms": 0, "started_at_server_ms": 0, "max_ms": 0, "count_down": false},
						"TimeoutClock": {"running": false, "base_ms": 0, "started_at_server_ms": 0, "max_ms": 0, "count_down": false},
						"Teams": [{"TimeoutsLeft": 3, "ReviewsLeft": 1}, {"TimeoutsLeft": 2, "ReviewsLeft": 1}]
					},
					"jam_count": 1,
					"box_trips": [{
						"id": 1, "team": 1, "skater_id": "3", "role": "blocker", "penalties": 1,
						"duration_ms": 30000, "served": {"running": true, "base_ms": 0, "started_at_server_ms": 3000, "max_ms": 0, "count_down": false},
						"ended": false, "started_in_jam": {"Period": 1, "Number": 1}
					}],
					"rosters": [[{"id": "3", "number": "3", "name": "Blocker 3", "injury_recorded_jam": {"Period": 0, "Number": 0}}], null],
					"unrostered": [null, null]
				},
				{"transition": "", "state": {}, "rosters": [null, null], "unrostered": [null, null]},
				{"transition": "", "state": {}, "rosters": [null, null], "unrostered": [null, null]},
				{"transition": "", "state": {}, "rosters": [null, null], "unrostered": [null, null]}
			]
		}
	}`
	fromLegacy, err := engine.UnmarshalSnapshot(rules, []byte(legacyJSON))
	must(t, err)
	st := fromLegacy.State()
	if st.Phase != engine.PhaseLineup || !st.PeriodClock.Running || st.PeriodClock.BaseMs != 1_800_000 ||
		st.JamClock.BaseMs != 110_000 || !st.LineupClock.Running || st.LineupClock.StartedAtServerMs != 11_000 ||
		st.Teams[0].TimeoutsLeft != 3 || st.Teams[1].TimeoutsLeft != 2 || st.Teams[0].ReviewsLeft != 1 {
		t.Fatalf("legacy snapshot did not decode clocks/timeouts: %+v", st)
	}
	if fromLegacy.Score() != (engine.BoutScore{Home: 4, Away: 0}) || len(fromLegacy.BoxTrips(12_000)) != 1 {
		t.Fatalf("legacy snapshot did not decode score/box trips: score=%v trips=%+v", fromLegacy.Score(), fromLegacy.BoxTrips(12_000))
	}
	must(t, fromLegacy.ClockUndo(12_000))
	undone := fromLegacy.State()
	if undone.Phase != engine.PhaseJam || !undone.PeriodClock.Running || !undone.JamClock.Running ||
		undone.JamClock.BaseMs != 120_000 || undone.LineupClock.Running || undone.Teams[1].TimeoutsLeft != 2 ||
		!fromLegacy.BoxTrips(12_000)[0].Served.Running {
		t.Fatalf("ClockUndo on legacy snapshot must restore running jam clocks, timeouts, and box timer: state=%+v trips=%+v", undone, fromLegacy.BoxTrips(12_000))
	}

	// 2. New -> Old: verify a compact snapshot with a populated undo ring (ended + open box trips + injured skater)
	// decodes cleanly into the pre-compaction v1 wire schema.
	live := newGame(t, rules)
	must(t, live.SetTeamRoster(engine.Home, []engine.Skater{
		{ID: "1", Number: "1", Name: "Jammer 1", Captain: true},
		{ID: "3", Number: "3", Name: "Blocker 3"},
		{ID: "4", Number: "4", Name: "Blocker 4"},
	}))
	must(t, live.StartJam(1_000))
	j1 := engine.JamID{Period: 1, Number: 1}
	t1, err := live.StartBoxTrip(2_000, engine.Home, "3", 1)
	must(t, err)
	must(t, live.EndBoxTrip(12_000, t1))
	must(t, live.RecordSkaterInjury(18_000, j1, engine.Home, "1", true))
	must(t, live.EndJam(18_000))
	must(t, live.StartJam(50_000))
	_, err = live.StartBoxTrip(55_000, engine.Home, "4", 1)
	must(t, err)
	must(t, live.EndJam(60_000))

	compactData, err := live.MarshalSnapshot()
	must(t, err)
	var preCompactionV1 struct {
		Version  int              `json:"version"`
		State    engine.GameState `json:"state"`
		BoxTrips []struct {
			ID         int                `json:"id"`
			SkaterID   string             `json:"skater_id"`
			DurationMs int64              `json:"duration_ms"`
			Served     engine.ClockAnchor `json:"served"`
			Ended      bool               `json:"ended"`
		} `json:"box_trips"`
		Undo struct {
			Head int `json:"head"`
			Size int `json:"size"`
			Ring [5]struct {
				Transition string           `json:"transition"`
				State      engine.GameState `json:"state"`
				BoxTrips   []struct {
					Ended  bool               `json:"ended"`
					Served engine.ClockAnchor `json:"served"`
				} `json:"box_trips"`
				Rosters [2][]struct {
					ID           string `json:"id"`
					InjurySitOut int    `json:"injury_sit_out"`
				} `json:"rosters"`
			} `json:"ring"`
		} `json:"undo"`
	}
	must(t, json.Unmarshal(compactData, &preCompactionV1))
	if preCompactionV1.Version != 1 || len(preCompactionV1.BoxTrips) != 2 ||
		!preCompactionV1.BoxTrips[0].Ended || preCompactionV1.BoxTrips[1].Ended || preCompactionV1.BoxTrips[1].SkaterID != "4" {
		t.Fatalf("compact snapshot top-level box trips did not decode into pre-compaction v1 schema: %+v", preCompactionV1.BoxTrips)
	}
	if preCompactionV1.Undo.Size != 5 {
		t.Fatalf("expected separate injury and whistle slots, got %d", preCompactionV1.Undo.Size)
	}
	headEntry := preCompactionV1.Undo.Ring[preCompactionV1.Undo.Head]
	if headEntry.Transition != string(engine.TransitionEndJam) || !headEntry.State.JamClock.Running ||
		len(headEntry.BoxTrips) != 2 || !headEntry.BoxTrips[0].Ended || headEntry.BoxTrips[0].Served.BaseMs != 10_000 ||
		headEntry.BoxTrips[1].Ended || !headEntry.BoxTrips[1].Served.Running || headEntry.BoxTrips[1].Served.StartedAtServerMs != 55_000 {
		t.Fatalf("compact undo ring entry did not decode ended/open box trips into pre-compaction v1 schema: %+v", headEntry)
	}
	if len(headEntry.Rosters[0]) != 1 || headEntry.Rosters[0][0].ID != "1" || headEntry.Rosters[0][0].InjurySitOut != 3 {
		t.Fatalf("compact undo ring entry did not preserve injured skater for pre-compaction v1 schema: %+v", headEntry.Rosters[0])
	}
}
