package contracts

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"testing"
	"time"

	"jamline/internal/engine"
	"jamline/internal/service"
)

// Story: every station writes only its own domain: the SBO runs clocks and jams, SK1/SK2 and PLT1/PLT2 are pinned to
// home/away, PT records penalties, PBT runs the box, and the Head NSO's AllRoles token can act in every domain.
func TestStationsWriteOnlyTheirOwnDomain(t *testing.T) {
	b := newBackend(t)
	o := b.newOwner(t)
	bout := o.newBout(t)
	c := o.fullCrew(t, bout)
	jam := b.command(t, c.sbo, bout.ID, service.Command{Type: "start_jam"})
	p, j := jam.State.Period, jam.State.Jam
	home12, away9 := o.skater(o.home, "12"), o.skater(o.away, "9")
	refused := []struct {
		name, token string
		cmd         service.Command
	}{
		{"sk1 cannot run the jam clock", c.sk1, service.Command{Type: "end_jam"}},
		{"sk1 cannot score for away", c.sk1, service.Command{Type: "set_lead", Team: "away", Period: p, Jam: j, Value: yes}},
		{"plt2 cannot set the home lineup", c.plt2, service.Command{Type: "set_jam_lineup", Team: "home", Period: p, Jam: j, Lineup: &service.Lineup{Jammer: home12}}},
		{"plt1 cannot record penalties", c.plt1, service.Command{Type: "record_penalty", Team: "home", Period: p, Jam: j, SkaterID: home12, Code: "B"}},
		{"pt cannot seat skaters", c.pt, service.Command{Type: "start_box_trip", Team: "away", SkaterID: away9, Penalties: 1}},
		{"pbt cannot score", c.pbt, service.Command{Type: "advance_trip", Team: "home", Period: p, Jam: j}},
		{"sbo cannot load rosters", c.sbo, service.Command{Type: "set_team_roster", Team: "home"}},
	}
	for _, tc := range refused {
		if err := b.commandErr(tc.token, bout.ID, tc.cmd); !errors.Is(err, service.ErrRoleNotPermitted) {
			t.Fatalf("%s: got %v", tc.name, err)
		}
	}
	b.command(t, c.sk1, bout.ID, service.Command{Type: "set_lead", Period: p, Jam: j, Value: yes})
	b.command(t, c.plt2, bout.ID, service.Command{Type: "set_jam_lineup", Period: p, Jam: j, Lineup: &service.Lineup{Jammer: away9, Blockers: []string{o.skater(o.away, "3")}}})
	pen := b.command(t, c.pt, bout.ID, service.Command{Type: "record_penalty", Team: "away", Period: p, Jam: j, SkaterID: away9, Code: "X"})
	seat := b.command(t, c.pbt, bout.ID, service.Command{Type: "start_box_trip", Team: "away", SkaterID: away9, Penalties: 1})
	if pen.PenaltyID == "" || seat.BoxTripID == "" {
		t.Fatalf("created ids missing: penalty=%q box=%q", pen.PenaltyID, seat.BoxTripID)
	}
	hnso := o.hnsoToken(t, bout)
	b.command(t, hnso, bout.ID, service.Command{Type: "advance_trip", Team: "away", Period: p, Jam: j, Trip: 1})
	b.command(t, hnso, bout.ID, service.Command{Type: "end_jam"})
	b.command(t, hnso, bout.ID, service.Command{Type: "remove_skater_from_play", Team: "home", SkaterID: o.skater(o.home, "44"), Reason: "expulsion"})
	if b.count(t, `SELECT COUNT(*) FROM bouts WHERE bout_id = $1 AND status = 'live'`, bout.ID) != 1 {
		t.Fatal("the first start_jam must move the bout from scheduled to live")
	}
}

// Story: a scorekeeper's phone retries a tap after a Wi-Fi blip; the same Idempotency-Key replays the original response
// without a second event, reusing the key for a different command is refused, and keys are scoped per role.
func TestIdempotencyKeysReplayOnceAndAreScopedByRole(t *testing.T) {
	b := newBackend(t)
	o := b.newOwner(t)
	bout := o.newBout(t)
	c := o.fullCrew(t, bout)
	jam := b.command(t, c.sbo, bout.ID, service.Command{Type: "start_jam"})
	p, j := jam.State.Period, jam.State.Jam
	ctx := context.Background()
	first, err := b.svc.ApplyCommand(ctx, c.sk1, bout.ID, "tap-1", service.Command{Type: "set_lead", Period: p, Jam: j, Value: yes})
	must(t, err)
	again, err := b.svc.ApplyCommand(ctx, c.sk1, bout.ID, "tap-1", service.Command{Type: "set_lead", Period: p, Jam: j, Value: yes})
	must(t, err)
	if !again.Replayed || again.EventID != first.EventID {
		t.Fatalf("retry must replay event %s, got %+v", first.EventID, again)
	}
	if _, err := b.svc.ApplyCommand(ctx, c.sk1, bout.ID, "tap-1", service.Command{Type: "set_lost", Period: p, Jam: j, Value: yes}); !errors.Is(err, service.ErrIdempotencyKeyReused) {
		t.Fatalf("key reuse must be refused, got %v", err)
	}
	if _, err := b.svc.ApplyCommand(ctx, c.sk2, bout.ID, "tap-1", service.Command{Type: "set_lost", Period: p, Jam: j, Value: yes}); err != nil {
		t.Fatalf("keys are scoped per role: %v", err)
	}
	if n := b.count(t, `SELECT COUNT(*) FROM bout_events WHERE bout_id = $1 AND event_type IN ('set_lead', 'set_lost')`, bout.ID); n != 2 {
		t.Fatalf("want 2 scoring events, got %d", n)
	}
	r := b.browser(t).do(http.MethodPost, "/api/bouts/"+bout.ID+"/commands", map[string]string{"Authorization": "Bearer " + c.sk1}, service.Command{Type: "set_lost", Period: p, Jam: j, Value: no})
	if r.status != http.StatusBadRequest || r.code() != "IDEMPOTENCY_KEY_REQUIRED" {
		t.Fatalf("missing Idempotency-Key: %d %s", r.status, r.raw)
	}
}

// Story: the SBO laptop's worker stamps transitions with client_occurred_at_server_ms. Stamps up to 45 s in the past or
// 2 s in the future are honored; anything outside is DRIFT_EXCEEDED so the client resyncs /api/time.
func TestClientStampsAreBoundedByDriftWindow(t *testing.T) {
	clock := newTestClock()
	b := newBackendWith(t, func(c *service.Config, _ *service.HandlerConfig) { c.Now = clock.Now })
	o := b.newOwner(t)
	bout := o.newBout(t)
	sbo := o.claim(t, bout, "sbo", "laptop", "Alex")
	now := clock.Now().UnixMilli()
	for _, at := range []int64{now - 46_000, now + 2_500} {
		r := b.browser(t).do(http.MethodPost, "/api/bouts/"+bout.ID+"/commands", bearer(sbo), map[string]any{"type": "start_jam", "client_occurred_at_server_ms": at})
		if r.status != http.StatusUnprocessableEntity || r.code() != "DRIFT_EXCEEDED" {
			t.Fatalf("stamp %+d ms: %d %s", at-now, r.status, r.raw)
		}
	}
	jam := b.command(t, sbo, bout.ID, service.Command{Type: "start_jam", ClientAtMs: now - 44_000})
	if jam.AtMs != now-44_000 || jam.State.JamClock.StartedAtServerMs != now-44_000 {
		t.Fatalf("an in-window stamp must anchor the clock: at=%d started=%d", jam.AtMs, jam.State.JamClock.StartedAtServerMs)
	}
}

func TestDelayedClockRecovery(t *testing.T) {
	clock := newTestClock()
	b := newBackendWith(t, func(c *service.Config, _ *service.HandlerConfig) { c.Now = clock.Now })
	o := b.newOwner(t)
	bout := o.newBout(t)
	sbo := o.claim(t, bout, "sbo", "laptop", "Alex")
	path := "/api/bouts/" + bout.ID + "/commands"
	snap, err := b.svc.NSOSnapshot(t.Context(), sbo, bout.ID)
	if err != nil {
		t.Fatal(err)
	}
	at := clock.Now().UnixMilli()
	start := service.Command{Type: "start_jam", ClientAtMs: at}
	end := service.Command{Type: "end_jam", ClientAtMs: at + 35_000}
	clock.advance(55 * time.Second)
	recoverTaps := func(cursor int64, second service.Command) response {
		return b.browser(t).do(http.MethodPost, path, bearer(sbo), map[string]any{
			"clock_recovery": map[string]any{"after_ts": cursor, "taps": []map[string]any{
				{"key": "start", "command": start}, {"key": "end", "command": second},
			}},
		})
	}
	if r := recoverTaps(99, end); r.code() != "PRECONDITION_FAILED" {
		t.Fatalf("changed cursor: %d %s", r.status, r.raw)
	}
	if r := recoverTaps(snap.LastEventTs, service.Command{Type: "start_jam", ClientAtMs: at + 1}); r.status != 422 {
		t.Fatalf("invalid second tap must roll back both: %d %s", r.status, r.raw)
	}
	for range 2 {
		r := recoverTaps(snap.LastEventTs, end)
		var result service.CommandResult
		if r.status != 200 || json.Unmarshal(r.raw, &result) != nil || result.State.Jam != 1 || result.State.LineupClock.StartedAtServerMs != at+35_000 {
			t.Fatalf("recover original jam: %d %s", r.status, r.raw)
		}
	}
	retry := func() (service.CommandResult, error) {
		return b.svc.ApplyCommand(context.Background(), sbo, bout.ID, "start", start)
	}
	if result, err := retry(); err != nil || !result.Replayed || result.AtMs != at {
		t.Fatalf("lost response after drift: %+v %v", result, err)
	}
	if r := o.post("/api/bouts/"+bout.ID+"/role-locks/revoke", map[string]string{"role": "sbo"}); r.status != 200 {
		t.Fatal(r.status)
	}
	if _, err := retry(); !errors.Is(err, service.ErrStaleLease) {
		t.Fatalf("revoked retry: %v", err)
	}
}

func TestClockRecoveryAcrossSiblingEdits(t *testing.T) {
	clock := newTestClock()
	b := newBackendWith(t, func(c *service.Config, _ *service.HandlerConfig) { c.Now = clock.Now })
	o := b.newOwner(t)
	bout := o.newBout(t)
	c := o.fullCrew(t, bout)
	jam := b.command(t, c.sbo, bout.ID, service.Command{Type: "start_jam"})
	clock.advance(10 * time.Second)
	at := clock.Now().UnixMilli()
	clock.advance(55 * time.Second)
	away := o.skater(o.away, "9")
	b.command(t, c.sk1, bout.ID, service.Command{Type: "advance_trip", Period: 1, Jam: 1, Trip: 1})
	b.command(t, c.pt, bout.ID, service.Command{Type: "record_penalty", Team: "away", Period: 1, Jam: 1, SkaterID: away, Code: "X"})
	recoverJam := func(cursor, end, start int64, key string) response {
		return b.browser(t).do(http.MethodPost, "/api/bouts/"+bout.ID+"/commands", bearer(c.sbo), map[string]any{
			"clock_recovery": map[string]any{"after_ts": cursor, "taps": []map[string]any{
				{"key": key + "-end", "command": service.Command{Type: "end_jam", ClientAtMs: end}},
				{"key": key + "-start", "command": service.Command{Type: "start_jam", ClientAtMs: start}},
			}},
		})
	}
	now := clock.Now().UnixMilli()
	if r := recoverJam(jam.CreatedAtMs, at, now+2500, "skew"); r.code() != "PRECONDITION_FAILED" {
		t.Fatalf("excessive skew: %d %s", r.status, r.raw)
	}
	r := recoverJam(jam.CreatedAtMs, at, now+100, "skew")
	var result service.CommandResult
	if r.status != 200 || json.Unmarshal(r.raw, &result) != nil || result.State.Jam != 2 ||
		result.State.JamClock.StartedAtServerMs != now+100 || result.State.Teams.Away.PenaltyCounts[away] != 1 {
		t.Fatalf("sibling edits and small skew: %d %s", r.status, r.raw)
	}
	clock.advance(5 * time.Second)
	b.command(t, c.pbt, bout.ID, service.Command{Type: "start_box_trip", Team: "away", SkaterID: away, Penalties: 1})
	clock.advance(time.Minute)
	if r := recoverJam(result.CreatedAtMs, now+1000, now+4000, "box"); r.code() != "PRECONDITION_FAILED" {
		t.Fatalf("cannot rewind a running box timer: %d %s", r.status, r.raw)
	}
}

// Story: the SBO worker sees the jam clock hit zero and commits the expiry with its (period, jam) precondition; a stale
// replay from the outbox after the jam already ended is PRECONDITION_FAILED and dropped, not a rule error.
func TestCommitClockExpiryNeedsMatchingPreconditions(t *testing.T) {
	clock := newTestClock()
	b := newBackendWith(t, func(c *service.Config, _ *service.HandlerConfig) { c.Now = clock.Now })
	o := b.newOwner(t)
	bout := o.newBout(t)
	sbo := o.claim(t, bout, "sbo", "laptop", "Alex")
	jam := b.command(t, sbo, bout.ID, service.Command{Type: "start_jam"})
	if err := b.commandErr(sbo, bout.ID, service.Command{Type: "commit_clock_expiry", ExpectedPeriod: 1, ExpectedJam: 1}); !errors.Is(err, service.ErrPreconditionFailed) {
		t.Fatalf("an expiry before the jam clock ran out must be PRECONDITION_FAILED, got %v", err)
	}
	clock.advance(121 * time.Second)
	ended := b.command(t, sbo, bout.ID, service.Command{Type: "commit_clock_expiry", ExpectedPeriod: 1, ExpectedJam: 1})
	if ended.State.Phase != "lineup" || ended.State.JamClock.ComputeDisplayMs(ended.AtMs) != 0 {
		t.Fatalf("expiry must end the jam at 0:00, got phase %s", ended.State.Phase)
	}
	if got := ended.State.LineupClock.StartedAtServerMs; got != jam.State.JamClock.StartedAtServerMs+jam.State.JamClock.BaseMs {
		t.Fatalf("lineup must start at the jam clock's expiry instant, got %d", got)
	}
	r := b.browser(t).do(http.MethodPost, "/api/bouts/"+bout.ID+"/commands", bearer(sbo), service.Command{Type: "commit_clock_expiry", ExpectedPeriod: 1, ExpectedJam: 1})
	if r.status != http.StatusOK {
		t.Fatalf("an expiry replayed in lineup for the same jam is a harmless no-op, got %d %s", r.status, r.raw)
	}
	r = b.browser(t).do(http.MethodPost, "/api/bouts/"+bout.ID+"/commands", bearer(sbo), service.Command{Type: "commit_clock_expiry", ExpectedPeriod: 1, ExpectedJam: 7})
	if r.status != http.StatusConflict || r.code() != "PRECONDITION_FAILED" {
		t.Fatalf("stale expiry: %d %s", r.status, r.raw)
	}
}

// Story: an NSO tablet reconnects after a dropout and asks for events since its last seen timestamp; it gets every event
// from after_ts - 5000 onward with event ids to dedupe plus the authoritative state, and spectators got exactly one
// public delta per command with no NSO-internal fields.
func TestNSOCatchUpAndPublicFanOut(t *testing.T) {
	b := newBackend(t)
	o := b.newOwner(t)
	bout := o.newBout(t)
	c := o.fullCrew(t, bout)
	jam := b.command(t, c.sbo, bout.ID, service.Command{Type: "start_jam"})
	b.command(t, c.sk1, bout.ID, service.Command{Type: "set_lead", Period: 1, Jam: 1, Value: yes})
	b.command(t, c.pbt, bout.ID, service.Command{Type: "start_box_trip", Team: "away", SkaterID: o.skater(o.away, "3"), Penalties: 1})
	b.command(t, c.sbo, bout.ID, service.Command{Type: "end_jam"})

	public := b.pub.on(service.PublicChannel(bout.ID))
	if len(public) != 4 {
		t.Fatalf("want 4 public deltas, got %d", len(public))
	}
	raw, _ := json.Marshal(public)
	var deltas []map[string]any
	must(t, json.Unmarshal(raw, &deltas))
	for _, d := range deltas {
		if _, leaked := d["actor_role"]; leaked {
			t.Fatalf("public delta leaked actor_role: %v", d)
		}
	}
	dev := b.browser(t)
	if r := dev.get("/api/bouts/" + bout.ID + "/events?after_ts=0"); r.status != http.StatusUnauthorized {
		t.Fatalf("catch-up needs a scoped token, got %d", r.status)
	}
	var page service.EventPage
	dev.into(dev.do(http.MethodGet, "/api/bouts/"+bout.ID+"/events?after_ts="+strconv.FormatInt(jam.CreatedAtMs+60_000, 10),
		map[string]string{"Authorization": "Bearer " + c.sk2}, nil), &page)
	if len(page.Events) != 0 {
		t.Fatalf("nothing happened after after_ts, got %d events", len(page.Events))
	}
	dev.into(dev.do(http.MethodGet, "/api/bouts/"+bout.ID+"/events?after_ts="+strconv.FormatInt(jam.CreatedAtMs+4_000, 10),
		map[string]string{"Authorization": "Bearer " + c.sk2}, nil), &page)
	if len(page.Events) < 4 || page.Events[len(page.Events)-1].Type != "end_jam" || page.State.Phase != "lineup" || page.LastEventTs < jam.CreatedAtMs {
		t.Fatalf("catch-up within the 5 s overlap must return the jam's events: %d events, phase %s", len(page.Events), page.State.Phase)
	}
	seen := map[string]bool{}
	for _, e := range page.Events {
		if seen[e.EventID] || e.EventID == "" {
			t.Fatalf("event ids must be unique and present: %+v", e)
		}
		seen[e.EventID] = true
	}
}

func TestUpcomingLineupSurvivesReloadAfterEligibilityWarning(t *testing.T) {
	b := newBackend(t)
	o := b.newOwner(t)
	bout := o.newBout(t)
	c := o.fullCrew(t, bout)
	jammer := o.skater(o.home, "12")
	b.command(t, c.sbo, bout.ID, service.Command{Type: "start_jam"})
	b.command(t, c.plt1, bout.ID, service.Command{Type: "record_skater_injury", Period: 1, Jam: 1, SkaterID: jammer, Value: yes})
	b.command(t, c.sbo, bout.ID, service.Command{Type: "end_jam"})
	b.command(t, c.plt1, bout.ID, service.Command{Type: "set_jam_lineup", Period: 1, Jam: 2, Lineup: &service.Lineup{Jammer: jammer}})
	snap, err := b.svc.NSOSnapshot(t.Context(), c.plt1, bout.ID)
	must(t, err)
	if len(snap.Lineups) != 1 || snap.Lineups[0].Jam != 2 || snap.Lineups[0].Lineup.Jammer != jammer {
		t.Fatalf("expected the recorded upcoming lineup before the whistle, got %+v", snap.Lineups)
	}
}

// Story: spectator, NSO, and StatsBook reads agree on a jam after a timeout and undo.
func TestCommandsPersistOfficiatingStateWithoutRelationalProjections(t *testing.T) {
	b := newBackend(t)
	o := b.newOwner(t)
	bout := o.newBout(t)
	c := o.fullCrew(t, bout)
	home12, away9 := o.skater(o.home, "12"), o.skater(o.away, "9")
	b.command(t, c.sbo, bout.ID, service.Command{Type: "start_jam"})
	b.command(t, c.plt1, bout.ID, service.Command{Type: "set_jam_lineup", Period: 1, Jam: 1, Lineup: &service.Lineup{Jammer: home12, Blockers: []string{o.skater(o.home, "7")}}})
	b.command(t, c.sk1, bout.ID, service.Command{Type: "set_lead", Period: 1, Jam: 1, Value: yes})
	b.command(t, c.sk1, bout.ID, service.Command{Type: "advance_trip", Period: 1, Jam: 1, Trip: 1})
	b.command(t, c.sk1, bout.ID, service.Command{Type: "set_trip_score", Period: 1, Jam: 1, Trip: 2, Points: service.TripPoints{BeforeStarPass: 4}})
	b.command(t, c.pt, bout.ID, service.Command{Type: "record_penalty", Team: "away", Period: 1, Jam: 1, SkaterID: away9, Code: "C"})
	box := b.command(t, c.pbt, bout.ID, service.Command{Type: "start_box_trip", Team: "away", SkaterID: away9, Penalties: 1})
	b.command(t, c.sbo, bout.ID, service.Command{Type: "end_jam"})
	b.command(t, c.sbo, bout.ID, service.Command{Type: "start_team_timeout", Team: "away"})
	b.command(t, c.sbo, bout.ID, service.Command{Type: "end_timeout"})
	b.command(t, c.sbo, bout.ID, service.Command{Type: "start_official_timeout"})
	b.command(t, c.sbo, bout.ID, service.Command{Type: "clock_undo"})

	ctx := context.Background()
	snap, err := b.svc.PublicSnapshot(ctx, bout.ShortCode)
	must(t, err)
	away := snap.State.Teams.Away
	if snap.State.Score.Home != 4 || snap.State.Phase != engine.PhaseAfterTimeout || away.TimeoutsLeft != snap.State.Ruleset.TeamTimeouts-1 {
		t.Fatalf("scoreboard must show four points and one used team timeout after undo, got %+v", snap.State)
	}
	if away.PenaltyCounts[away9] != 1 || len(away.Box) != 1 || away.Box[0].BoxTripID != box.BoxTripID || away.Box[0].SkaterID != away9 {
		t.Fatalf("scoreboard must show the away skater's penalty and box trip, got %+v", away)
	}
	nso, err := b.svc.NSOSnapshot(ctx, c.pt, bout.ID)
	must(t, err)
	if len(nso.Penalties) != 1 || nso.Penalties[0].Code != "C" || nso.Penalties[0].BoxTripID != box.BoxTripID {
		t.Fatalf("NSO hydrate must preserve the penalty and its box link, got %+v", nso.Penalties)
	}
	if len(nso.Lineups) != 1 || nso.Lineups[0].Lineup.Jammer != home12 {
		t.Fatalf("NSO hydrate must preserve the lineup, got %+v", nso.Lineups)
	}
	data, err := b.svc.StatsbookData(ctx, bout.ID)
	must(t, err)
	jam := engine.JamID{Period: 1, Number: 1}
	score, ok := data.Game.TeamJamScore(jam, engine.Home)
	if !ok || !score.DisplayLead() || len(score.Trips) != 2 || score.Trips[1].BeforeStarPass != 4 {
		t.Fatalf("StatsBook must retain the jam's lead and scoring trips, got %+v", score)
	}
}

// Story: a command hydrates the bout from its newest state row, not from the event log. Wiping the log mid-bout leaves
// play and the score intact, each command appends exactly one state row, and the ring never holds more than five.
func TestCommandsHydrateFromTheStateRingNotTheEventLog(t *testing.T) {
	b := newBackend(t)
	o := b.newOwner(t)
	bout := o.newBout(t)
	c := o.fullCrew(t, bout)
	latestSeq := func() int {
		return b.count(t, `SELECT COALESCE(MAX(snapshot_seq), 0) FROM bout_clock_snapshots WHERE bout_id = $1`, bout.ID)
	}
	if got := latestSeq(); got != 1 {
		t.Fatalf("bout creation must write state row 1, got %d", got)
	}
	b.command(t, c.sbo, bout.ID, service.Command{Type: "start_jam"})
	b.command(t, c.sk1, bout.ID, service.Command{Type: "set_lead", Period: 1, Jam: 1, Value: yes})
	b.command(t, c.sk1, bout.ID, service.Command{Type: "advance_trip", Period: 1, Jam: 1, Trip: 1})
	b.command(t, c.sk1, bout.ID, service.Command{Type: "set_trip_score", Period: 1, Jam: 1, Trip: 2, Points: service.TripPoints{BeforeStarPass: 3}})
	if got := latestSeq(); got != 5 {
		t.Fatalf("each command appends one state row: want seq 5, got %d", got)
	}

	if _, err := b.pool.Exec(context.Background(), `DELETE FROM bout_events WHERE bout_id = $1`, bout.ID); err != nil {
		t.Fatal(err)
	}
	res := b.command(t, c.sk1, bout.ID, service.Command{Type: "advance_trip", Period: 1, Jam: 1, Trip: 2})
	if res.State.Score.Home != 3 || res.State.Phase != "jam" || res.State.Teams.Home.Jam == nil || len(res.State.Teams.Home.Jam.Trips) != 3 {
		t.Fatalf("state must survive without the event log, got %+v", res.State)
	}
	res = b.command(t, c.sbo, bout.ID, service.Command{Type: "end_jam"})
	if res.State.Phase != "lineup" || res.State.Score.Home != 3 {
		t.Fatalf("clock commands must continue from the state row, got %+v", res.State)
	}
	if got := b.count(t, `SELECT COUNT(*) FROM bout_events WHERE bout_id = $1`, bout.ID); got != 2 {
		t.Fatalf("each command still appends exactly one event, got %d", got)
	}
	if got := b.count(t, `SELECT COUNT(*) FROM bout_clock_snapshots WHERE bout_id = $1`, bout.ID); got != 5 {
		t.Fatalf("the state ring keeps the newest five rows, got %d", got)
	}
	if b.count(t, `SELECT COUNT(*) FROM bout_clock_snapshots WHERE bout_id = $1 AND snapshot_seq = 7 AND engine_json LIKE '{%'`, bout.ID) != 1 {
		t.Fatal("the newest state row must carry the engine state")
	}
}

// Story: the SBO undoes a jam start. Restore the clock anchors verbatim and remove the undone jam from the StatsBook.
func TestClockUndoRestoresAnchorsVerbatimAndRemovesTheUndoneJam(t *testing.T) {
	b := newBackend(t)
	o := b.newOwner(t)
	bout := o.newBout(t)
	c := o.fullCrew(t, bout)
	before, err := b.svc.PublicSnapshot(context.Background(), bout.ShortCode)
	must(t, err)
	started := b.command(t, c.sbo, bout.ID, service.Command{Type: "start_jam"})
	if started.State.Jam != 1 {
		t.Fatalf("the jam start must create jam 1, got %+v", started.State)
	}
	undone := b.command(t, c.sbo, bout.ID, service.Command{Type: "clock_undo"})
	if undone.State.Jam != 0 || undone.State.Phase != before.State.Phase {
		t.Fatalf("undo must return to the scheduled bout, got %+v", undone.State)
	}
	for name, pair := range map[string][2]any{
		"period":  {before.State.PeriodClock, undone.State.PeriodClock},
		"lineup":  {before.State.LineupClock, undone.State.LineupClock},
		"jam":     {before.State.JamClock, undone.State.JamClock},
		"timeout": {before.State.TimeoutClock, undone.State.TimeoutClock},
	} {
		if pair[0] != pair[1] {
			t.Fatalf("%s clock must be restored verbatim: before %+v, after undo %+v", name, pair[0], pair[1])
		}
	}
	data, err := b.svc.StatsbookData(context.Background(), bout.ID)
	must(t, err)
	if jams := data.Game.JamIDs(); len(jams) != 0 {
		t.Fatalf("the undone jam must be absent from StatsBook data, got %v", jams)
	}
	again := b.command(t, c.sbo, bout.ID, service.Command{Type: "start_jam"})
	if again.State.Jam != 1 || again.State.PeriodClock.StartedAtServerMs < started.State.PeriodClock.StartedAtServerMs {
		t.Fatalf("the next command must hydrate the undone state, got %+v", again.State)
	}
}

// Story: keep team timeouts and reviews distinct in the audit log and restore the scoreboard's allowances when the SBO undoes review retention.
func TestTimeoutAuditPreservesHistoryAndClockUndoRestoresReview(t *testing.T) {
	b := newBackend(t)
	o := b.newOwner(t)
	bout := o.newBout(t)
	c := o.fullCrew(t, bout)

	b.command(t, c.sbo, bout.ID, service.Command{Type: "start_jam"})
	b.command(t, c.sbo, bout.ID, service.Command{Type: "end_jam"})
	teamTimeout := b.command(t, c.sbo, bout.ID, service.Command{Type: "start_team_timeout", Team: "home"})
	b.command(t, c.sbo, bout.ID, service.Command{Type: "end_timeout"})
	reviewAsTimeout := b.command(t, c.sbo, bout.ID, service.Command{Type: "use_official_review_as_timeout", Team: "home"})
	b.command(t, c.sbo, bout.ID, service.Command{Type: "end_timeout"})

	before := b.command(t, c.sbo, bout.ID, service.Command{Type: "start_official_review", Team: "away"})
	retained := b.command(t, c.sbo, bout.ID, service.Command{Type: "set_official_review_retained", Team: "away", Value: yes})
	if away := retained.State.Teams.Away; !away.ReviewRetained || away.ReviewsLeft != before.State.Teams.Away.ReviewsLeft+1 {
		t.Fatalf("retaining a review must restore its allowance, got %+v", away)
	}
	b.command(t, c.sbo, bout.ID, service.Command{Type: "clock_undo"})
	page, err := b.svc.EventsAfter(context.Background(), c.sbo, bout.ID, 0)
	must(t, err)
	away, prior := page.State.Teams.Away, before.State.Teams.Away
	if away.ReviewRetained != prior.ReviewRetained || away.ReviewRetainable != prior.ReviewRetainable || away.ReviewsLeft != prior.ReviewsLeft {
		t.Fatalf("undo must restore the review state and allowance, got %+v, want %+v", away, prior)
	}

	recorded := map[string]string{}
	for _, event := range page.Events {
		recorded[event.EventID] = event.Type
	}
	if recorded[teamTimeout.EventID] != "start_team_timeout" || recorded[reviewAsTimeout.EventID] != "use_official_review_as_timeout" {
		t.Fatalf("audit log must preserve both the team timeout and the review, got %v", recorded)
	}
}

// Story: SK1 recording Calloff does not end the jam; when a non-clock station ends an active jam (such as PLT1 recording a jam-stopping skater injury), bouts.in_jam updates immediately.
func TestNonClockJamEndingUpdatesBoutSummary(t *testing.T) {
	b := newBackend(t)
	o := b.newOwner(t)
	bout := o.newBout(t)
	c := o.fullCrew(t, bout)

	b.command(t, c.sbo, bout.ID, service.Command{Type: "start_jam"})
	if b.count(t, `SELECT COUNT(*) FROM bouts WHERE bout_id = $1 AND in_jam`, bout.ID) != 1 {
		t.Fatal("start_jam must set bouts.in_jam = true")
	}
	b.command(t, c.sk1, bout.ID, service.Command{Type: "set_lead", Period: 1, Jam: 1, Value: yes})
	b.command(t, c.sk1, bout.ID, service.Command{Type: "set_calloff", Period: 1, Jam: 1, Value: yes})
	if b.count(t, `SELECT COUNT(*) FROM bouts WHERE bout_id = $1 AND in_jam`, bout.ID) != 1 {
		t.Fatal("scorekeeper set_calloff must only record the flag and leave bouts.in_jam = true")
	}
	b.command(t, c.plt1, bout.ID, service.Command{Type: "record_skater_injury", Period: 1, Jam: 1, SkaterID: "h-1", Value: yes})
	if b.count(t, `SELECT COUNT(*) FROM bouts WHERE bout_id = $1 AND in_jam`, bout.ID) != 1 {
		t.Fatal("PLT must leave bouts.in_jam set")
	}
}

// Story: Penalty Tracker writes are independent of jam/period clock transitions, so a penalty recorded, edited, or
// removed at t must not clamp or reject a slightly delayed SBO clock tap stamped before t.
func TestPenaltyCommandsDoNotClampDelayedSBOClockTaps(t *testing.T) {
	clk := newTestClock()
	b := newBackendWith(t, func(c *service.Config, _ *service.HandlerConfig) { c.Now = clk.Now })
	o := b.newOwner(t)
	bout := o.newBout(t)
	c := o.fullCrew(t, bout)
	away9 := o.skater(o.away, "9")

	started := b.command(t, c.sbo, bout.ID, service.Command{Type: "start_jam"})
	startMs := started.AtMs

	clk.advance(10 * time.Second)
	pen := b.command(t, c.pt, bout.ID, service.Command{
		Type: "record_penalty", Team: "away", Period: 1, Jam: 1, SkaterID: away9, Code: "B",
	})
	clk.advance(100 * time.Millisecond)
	b.command(t, c.pt, bout.ID, service.Command{
		Type: "edit_penalty", PenaltyID: pen.PenaltyID, Team: "away", Period: 1, Jam: 1, SkaterID: away9, Code: "C",
	})
	clk.advance(100 * time.Millisecond)
	b.command(t, c.pt, bout.ID, service.Command{
		Type: "remove_penalty", PenaltyID: pen.PenaltyID,
	})

	delayedTapMs := startMs + 9_500
	ended := b.command(t, c.sbo, bout.ID, service.Command{Type: "end_jam", ClientAtMs: delayedTapMs})
	if ended.AtMs != delayedTapMs {
		t.Fatalf("delayed SBO end_jam must land at %d, got clamped to %d", delayedTapMs, ended.AtMs)
	}
	wantJamRemaining := started.State.JamClock.BaseMs - 9_500
	if ended.State.JamClock.BaseMs != wantJamRemaining {
		t.Fatalf("jam clock must stop at delayed SBO tap (%d ms left), got %d ms", wantJamRemaining, ended.State.JamClock.BaseMs)
	}
}
