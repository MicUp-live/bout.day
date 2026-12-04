package contracts

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"jamline/internal/service"
)

// Story: the SBO taps Start Jam on flaky rink Wi-Fi; the outbox resends with the same Idempotency-Key and the jam starts exactly once.
func TestCommandRequiresIdempotencyKeyAndReplaysIt(t *testing.T) {
	b := newBackend(t)
	bout := b.newBout(t)
	sbo := b.lockRole(t, bout, "sbo", "laptop-alex", "Alex")
	path := "/api/bouts/" + bout + "/commands"

	resp, body := b.post(t, path, map[string]string{"Authorization": "Bearer " + sbo}, service.Command{Type: "start_jam"})
	if resp.StatusCode != http.StatusBadRequest || body["error"] != "idempotency_key_required" {
		t.Fatalf("a command without Idempotency-Key must be refused, got %d %v", resp.StatusCode, body)
	}

	headers := bearer(sbo)
	first, firstBody := b.post(t, path, headers, service.Command{Type: "start_jam"})
	again, againBody := b.post(t, path, headers, service.Command{Type: "start_jam"})
	if first.StatusCode != http.StatusOK || again.StatusCode != http.StatusOK || firstBody["seq"] != againBody["seq"] {
		t.Fatalf("a resent key should return the original result, got %d %v then %d %v", first.StatusCode, firstBody, again.StatusCode, againBody)
	}
	if again.Header.Get("Idempotency-Replayed") != "true" {
		t.Fatal("the replayed response should be marked as a replay")
	}
	if count, _ := b.eventCount(t, bout); count != 1 {
		t.Fatalf("the jam should start once, got %d events", count)
	}
	if deltas := b.pub.on("/bouts/" + bout + "/public"); len(deltas) != 1 {
		t.Fatalf("a replay must not publish again, got %d publishes", len(deltas))
	}

	resp, body = b.post(t, path, headers, service.Command{Type: "end_jam"})
	if resp.StatusCode != http.StatusUnprocessableEntity || body["error"] != "idempotency_key_reused" {
		t.Fatalf("reusing a key for a different command must be refused, got %d %v", resp.StatusCode, body)
	}
}

// Story: each NSO station writes only its own domain: SBO the clocks, SK1 Home and SK2 Away scoring, PBT the box.
func TestEachNSORoleWritesOnlyItsOwnDomain(t *testing.T) {
	b := newBackend(t)
	bout := b.newBout(t)
	sbo := b.lockRole(t, bout, "sbo", "laptop-alex", "Alex")
	sk1 := b.lockRole(t, bout, "sk1", "phone-ben", "Ben")
	pbt := b.lockRole(t, bout, "pbt", "tablet-cam", "Cam")
	jam := b.command(t, sbo, bout, service.Command{Type: "start_jam"})
	path := "/api/bouts/" + bout + "/commands"

	refusals := []struct {
		name  string
		token string
		cmd   service.Command
	}{
		{"SK1 ending the jam", sk1, service.Command{Type: "end_jam"}},
		{"SK1 scoring for Away", sk1, service.Command{Type: "set_lead", Team: "away", Period: jam.State.Period, Jam: jam.State.Jam, Value: true}},
		{"PBT awarding lead", pbt, service.Command{Type: "set_lead", Period: jam.State.Period, Jam: jam.State.Jam, Value: true}},
		{"SBO seating a skater", sbo, service.Command{Type: "start_box_trip", Team: "home", SkaterID: "12", Penalties: 1}},
	}
	for _, r := range refusals {
		if resp, body := b.post(t, path, bearer(r.token), r.cmd); resp.StatusCode != http.StatusForbidden {
			t.Fatalf("%s must be refused, got %d %v", r.name, resp.StatusCode, body)
		}
	}
	resp, body := b.post(t, path, bearer(pbt), service.Command{Type: "start_box_trip", Team: "home", SkaterID: "12", Penalties: 1})
	if resp.StatusCode != http.StatusOK || body["box_trip_id"] != "1" {
		t.Fatalf("PBT should seat a skater, got %d %v", resp.StatusCode, body)
	}
}

// Story: the SBO taps End Jam before any jam started; the engine refuses it and nothing is stored or broadcast.
func TestEngineRejectedCommandCommitsNothing(t *testing.T) {
	b := newBackend(t)
	bout := b.newBout(t)
	sbo := b.lockRole(t, bout, "sbo", "laptop-alex", "Alex")

	resp, body := b.post(t, "/api/bouts/"+bout+"/commands", bearer(sbo), service.Command{Type: "end_jam"})
	if resp.StatusCode != http.StatusUnprocessableEntity || body["error"] != "rejected" {
		t.Fatalf("an invalid transition must be rejected, got %d %v", resp.StatusCode, body)
	}
	if count, _ := b.eventCount(t, bout); count != 0 {
		t.Fatalf("a rejected command must not commit, got %d events", count)
	}
	if deltas := b.pub.on("/bouts/" + bout + "/public"); len(deltas) != 0 {
		t.Fatalf("a rejected command must not publish, got %d", len(deltas))
	}
}

// Story: Start Jam commits the anchored clocks and the live bout summary, then fans out one public delta.
func TestCommittedCommandPublishesOneDeltaAndPersistsClockAnchors(t *testing.T) {
	b := newBackend(t)
	bout := b.newBout(t)
	sbo := b.lockRole(t, bout, "sbo", "laptop-alex", "Alex")
	const tapMs = 1_800_000_000_000
	result := b.command(t, sbo, bout, service.Command{Type: "start_jam", AtMs: tapMs})

	deltas := b.pub.on("/bouts/" + bout + "/public")
	if len(deltas) != 1 || deltas[0].(service.CommandResult).Seq != result.Seq || result.Seq != 1 {
		t.Fatalf("one commit should publish one delta carrying its seq, got %+v", deltas)
	}
	var running bool
	var startedAt int64
	must(t, b.pool.QueryRow(context.Background(),
		`SELECT running, started_at_server_ms FROM bout_clocks WHERE bout_id = $1 AND clock_type = 'jam'`, bout).Scan(&running, &startedAt))
	if !running || startedAt != tapMs {
		t.Fatalf("the jam clock should be anchored at the SBO's server-aligned tap, got running=%v started=%d", running, startedAt)
	}
	var status string
	var inJam bool
	must(t, b.pool.QueryRow(context.Background(), `SELECT status, in_jam FROM bouts WHERE bout_id = $1`, bout).Scan(&status, &inJam))
	if status != "live" || !inJam {
		t.Fatalf("the bout summary should show a live jam, got %q in_jam=%v", status, inJam)
	}
}

// Story: an NSO device boots and calibrates its clock offset against GET /api/time before stamping any tap.
func TestServerTimeEndpointReturnsServerNow(t *testing.T) {
	b := newBackend(t)
	before := time.Now().UnixMilli()
	resp, err := http.Get(b.api.URL + "/api/time")
	must(t, err)
	defer resp.Body.Close()
	var body struct {
		ServerNowMs int64 `json:"server_now_ms"`
	}
	must(t, json.NewDecoder(resp.Body).Decode(&body))
	if resp.StatusCode != http.StatusOK || body.ServerNowMs < before || body.ServerNowMs > time.Now().UnixMilli() {
		t.Fatalf("GET /api/time should return the server's current time in ms, got %d %+v", resp.StatusCode, body)
	}
}
