package contracts

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"jamline/internal/engine"
	"jamline/internal/service"
	"jamline/internal/store"
)

func TestBusyBoutPublicEventsFitOneAppSyncPayload(t *testing.T) {
	clock := newTestClock()
	b := newBackendWith(t, func(config *service.Config, _ *service.HandlerConfig) { config.Now = clock.Now })
	o := b.newOwner(t)
	bout := o.newBout(t)
	crew := o.fullCrew(t, bout)
	seedBusyBout(t, b, bout.ID, clock.Now().UnixMilli()-23*70_000-50)

	for _, step := range []struct {
		token string
		cmd   service.Command
	}{
		{crew.sk1, service.Command{Type: "set_trip_score", Period: 1, Jam: 24, Trip: 4, Points: service.TripPoints{BeforeStarPass: 3}}},
		{crew.pbt, service.Command{Type: "start_box_trip", Team: "home", SkaterID: busySkaterID(engine.Home, 13), Penalties: 1}},
		{crew.sbo, service.Command{Type: "end_jam"}},
		{crew.sbo, service.Command{Type: "start_official_review", Team: "away"}},
	} {
		res := b.command(t, step.token, bout.ID, step.cmd)
		res.ActorRole = ""
		full, err := json.Marshal(res)
		must(t, err)
		wire := lastPublicCommand(t, b, bout.ID)
		t.Logf("%s: %d B full, %d B published", step.cmd.Type, len(full), len(wire))

		got := service.CommandResult{State: service.Snapshot{Ruleset: engine.StandardFlatTrackRules()}}
		must(t, json.Unmarshal(wire, &got))
		decoded, err := json.Marshal(got)
		must(t, err)
		if string(decoded) != string(full) {
			t.Fatalf("%s: the public event must preserve scoreboard state and omit the actor role", step.cmd.Type)
		}
		if len(full) <= 5_120 || len(wire) >= 5_000 {
			t.Fatalf("%s: want a boundary-crossing event to fit in 5 KB, got %d B → %d B", step.cmd.Type, len(full), len(wire))
		}
	}
}

func TestPublicCommandRulesWorkAcrossClientVersions(t *testing.T) {
	b := newBackend(t)
	o := b.newOwner(t)
	bout := o.newBout(t)
	edited := map[string]any{
		"title": bout.Title, "ruleset_id": "sevens",
		"ruleset_overrides": map[string]any{"reset_jam_number_each_period": false},
	}
	var updated service.BoutView
	o.into(o.do(http.MethodPut, "/api/bouts/"+bout.ID, nil, edited), &updated)
	var initial service.PublicSnapshot
	o.into(o.get("/api/bouts/"+bout.ShortCode+"/public-snapshot"), &initial)
	rules := initial.State.Ruleset
	if rules.TeamTimeouts != 0 || rules.ResetJamNumberEachPeriod || rules.Periods != 1 {
		t.Fatalf("initial hydration must contain the custom ruleset: %+v", rules)
	}

	token := o.claim(t, bout, "sbo", "rules-sbo", "Alex")
	result := b.command(t, token, bout.ID, service.Command{Type: "start_jam"})
	if result.State.Ruleset != rules {
		t.Fatalf("command response must contain full rules: %+v", result.State.Ruleset)
	}

	wire := lastPublicCommand(t, b, bout.ID)
	assertSparseRules(t, wire)
	decoded := service.CommandResult{State: service.Snapshot{Ruleset: engine.StandardFlatTrackRules()}}
	must(t, json.Unmarshal(wire, &decoded))
	if decoded.State.Ruleset != rules {
		t.Fatalf("a spectator who missed the change must reconstruct the correct rules: %+v", decoded.State.Ruleset)
	}
	var replay service.EventPage
	dev := b.browser(t)
	dev.into(dev.do(http.MethodGet, "/api/bouts/"+bout.ID+"/events?after_ts=0", bearer(token), nil), &replay)
	if replay.State.Ruleset != rules {
		t.Fatalf("catch-up must return full rules: %+v", replay.State.Ruleset)
	}
}

func assertSparseRules(t *testing.T, wire []byte) {
	t.Helper()
	var delta struct {
		State struct {
			Ruleset map[string]json.RawMessage `json:"ruleset"`
		} `json:"state"`
	}
	must(t, json.Unmarshal(wire, &delta))
	rules := delta.State.Ruleset
	if string(rules["team_timeouts"]) != "0" || string(rules["reset_jam_number_each_period"]) != "false" {
		t.Fatalf("nondefault zero and false must remain on the wire: %s", wire)
	}
	if _, exists := rules["jam_duration_ms"]; exists {
		t.Fatal("default jam duration should be omitted")
	}
}

func lastPublicCommand(t *testing.T, b *backend, boutID string) []byte {
	t.Helper()
	events := b.pub.on(service.PublicChannel(boutID))
	if len(events) == 0 {
		t.Fatal("expected a public event")
	}
	wire, err := json.Marshal(events[len(events)-1])
	must(t, err)
	return wire
}

func busySkaterID(side engine.TeamSide, index int) string {
	return fmt.Sprintf("%d%035d", side, index)
}

func seedBusyBout(t *testing.T, b *backend, boutID string, at int64) {
	t.Helper()
	game, err := engine.NewGame(engine.StandardFlatTrackRules())
	must(t, err)
	for _, side := range []engine.TeamSide{engine.Home, engine.Away} {
		roster := make([]engine.Skater, 15)
		for i := range roster {
			roster[i] = engine.Skater{ID: busySkaterID(side, i), Number: fmt.Sprint(i)}
		}
		must(t, game.SetTeamRoster(side, roster))
	}
	for n := range 24 {
		must(t, game.StartJam(at))
		jam := engine.JamID{Period: 1, Number: n + 1}
		for _, side := range []engine.TeamSide{engine.Home, engine.Away} {
			seedBusyJamTeam(t, game, jam, side, at)
		}
		if n < 23 {
			must(t, game.EndJam(at+45_000))
			at += 70_000
		}
	}
	for _, side := range []engine.TeamSide{engine.Home, engine.Away} {
		_, err := game.StartBoxTrip(at+31+int64(side), side, busySkaterID(side, 12), 1)
		must(t, err)
	}
	raw, err := game.MarshalSnapshot()
	must(t, err)
	must(t, b.repo.WithTx(context.Background(), func(ctx context.Context, tx store.Tx) error {
		current, err := tx.LatestClockSnapshot(ctx, boutID)
		if err != nil {
			return err
		}
		current.Seq++
		current.AtMs = game.LastCommandMs()
		current.EngineJSON = string(raw)
		return tx.InsertClockSnapshot(ctx, boutID, current)
	}))
}

func seedBusyJamTeam(t *testing.T, game *engine.Game, jam engine.JamID, side engine.TeamSide, at int64) {
	t.Helper()
	skater := func(offset int) string { return busySkaterID(side, (jam.Number-1+offset)%15) }
	must(t, game.SetJamLineup(jam, side, skater(0), skater(1), []string{skater(2), skater(3), skater(4)}))
	for trip := 2; trip <= 4; trip++ {
		must(t, game.AdvanceTrip(jam, side, trip-1))
		must(t, game.SetTripScore(jam, side, trip, engine.TripScore{BeforeStarPass: 4}))
	}
	for i := 2; i <= 3; i++ {
		offset := int64(2*i + 10*int(side))
		_, err := game.RecordPenalty(at+offset, side, skater(i), "C", jam, false)
		must(t, err)
		_, err = game.StartBoxTrip(at+offset+1, side, skater(i), 1)
		must(t, err)
	}
}
