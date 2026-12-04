package contracts

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"jamline/internal/engine"
	"jamline/internal/service"
)

func get(t *testing.T, b *backend, path string, out any) *http.Response {
	t.Helper()
	return getWith(t, b, path, nil, out)
}

func getWith(t *testing.T, b *backend, path string, headers map[string]string, out any) *http.Response {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, b.api.URL+path, nil)
	must(t, err)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := httpClient.Do(req)
	must(t, err)
	defer resp.Body.Close()
	if out != nil {
		must(t, json.NewDecoder(resp.Body).Decode(out))
	}
	return resp
}

// Story: a fan scans the halftime QR; the phone hydrates from one cacheable public snapshot carrying the live state and the bout's active sponsors.
func TestSpectatorHydratesFromPublicSnapshotWithSponsorManifest(t *testing.T) {
	b := newBackend(t)
	ctx := context.Background()
	bout, code := "bout-"+randomID(), "c"+randomID()
	must(t, b.svc.CreateBout(ctx, service.BoutSpec{
		ID: bout, ShortCode: code, LeagueID: "league-snap", SanctioningBody: "Flat Track Open",
		Ruleset: engine.StandardFlatTrackRules(), JoinPIN: joinPIN,
	}))
	_, err := b.pool.Exec(ctx, `INSERT INTO sponsors (league_id, sponsor_id, name, tier, asset_key, click_url, active) VALUES
		('league-snap', 'sp-bout', 'Bout Bakery', 'banner', 'sponsors/league-snap/bakery.webp', 'https://bakery.example', TRUE),
		('league-snap', 'sp-tires', 'Rink Tires', 'presenting', 'sponsors/league-snap/tires.webp', NULL, TRUE),
		('league-snap', 'sp-off', 'Old Optics', 'ticker', 'sponsors/league-snap/optics.webp', NULL, FALSE)
		ON CONFLICT DO NOTHING`)
	must(t, err)
	_, err = b.pool.Exec(ctx, `INSERT INTO bout_sponsors (scope_id, sponsor_id, sort_order) VALUES ($1, 'sp-bout', 2), ($1, 'sp-tires', 1), ($1, 'sp-off', 0)`,
		bout)
	must(t, err)
	sbo := b.lockRole(t, bout, "sbo", "laptop-alex", "Alex")
	b.command(t, sbo, bout, service.Command{Type: "start_jam"})

	var snap service.PublicSnapshot
	resp := get(t, b, "/api/bouts/"+code+"/public-snapshot", &snap)
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Cache-Control") != "public, max-age=2" {
		t.Fatalf("the snapshot should be served with a 2s public cache, got %d %q", resp.StatusCode, resp.Header.Get("Cache-Control"))
	}
	if snap.BoutID != bout || snap.Seq != 1 || snap.Status != "live" || snap.State.Phase != engine.PhaseJam || !snap.State.JamClock.Running ||
		snap.SanctioningBody != "Flat Track Open" || snap.ServerNowMs == 0 {
		t.Fatalf("the snapshot should carry the live jam at seq 1, got %+v", snap)
	}
	if len(snap.Sponsors) != 2 || snap.Sponsors[0].SponsorID != "sp-tires" || snap.Sponsors[1].SponsorID != "sp-bout" ||
		snap.Sponsors[1].AssetURL != "/sponsors/league-snap/bakery.webp" || snap.Sponsors[1].ClickURL != "https://bakery.example" {
		t.Fatalf("the manifest should list the bout's active sponsors in sort order and omit the inactive one, got %+v", snap.Sponsors)
	}
	if resp := get(t, b, "/api/bouts/no-such-code/public-snapshot", nil); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("an unknown bout code should be 404, got %d", resp.StatusCode)
	}
}

// Story: an NSO tablet drops off Wi-Fi, reconnects, and replays exactly the deltas it missed from after_seq before resuming live;
// spectators have no raw event feed and the NSO-internal actor role never reaches the public channel.
func TestReconnectingClientCatchesUpExactlyThePublishedDeltas(t *testing.T) {
	b := newBackend(t)
	bout := b.newBout(t)
	s := openJam(t, b, bout)
	b.command(t, s.pbt, bout, service.Command{Type: "start_box_trip", Team: "away", SkaterID: "9", Penalties: 1})
	b.command(t, s.sk1, bout, service.Command{Type: "set_lead", Period: s.jam.State.Period, Jam: s.jam.State.Jam, Value: yes})
	b.command(t, s.sbo, bout, service.Command{Type: "end_jam"})

	published, err := json.Marshal(b.pub.on("/bouts/" + bout + "/public"))
	must(t, err)
	if resp := get(t, b, "/api/bouts/"+bout+"/events?after_seq=0", nil); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("raw catch-up without an NSO token or Head NSO session must be refused, got %d", resp.StatusCode)
	}
	nso := map[string]string{"Authorization": "Bearer " + s.pbt}
	var page service.EventPage
	if resp := getWith(t, b, "/api/bouts/"+bout+"/events?after_seq=0", nso, &page); resp.StatusCode != http.StatusOK {
		t.Fatalf("catch-up should succeed, got %d", resp.StatusCode)
	}
	public := make([]service.CommandResult, len(page.Events))
	for i, e := range page.Events {
		if e.ActorRole == "" {
			t.Fatalf("NSO catch-up should keep the actor role, got %+v", e)
		}
		e.ActorRole = ""
		public[i] = e
	}
	replayed, err := json.Marshal(public)
	must(t, err)
	if string(replayed) != string(published) || page.LatestSeq != 4 {
		t.Fatalf("catch-up should return the published deltas verbatim\npublished %s\nreplayed  %s", published, replayed)
	}
	getWith(t, b, "/api/bouts/"+bout+"/events?after_seq=2", map[string]string{hnsoHeader: "logged-in"}, &page)
	if len(page.Events) != 2 || page.Events[0].Seq != 3 || page.Events[0].ActorRole != "sk1" || page.Events[1].Type != "end_jam" {
		t.Fatalf("catch-up should return only events after after_seq, got %+v", page.Events)
	}
	if resp := getWith(t, b, "/api/bouts/"+bout+"/events", nso, nil); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("after_seq is required, got %d", resp.StatusCode)
	}
}

// Story: a tablet returns after a long outage; catch-up stops at 200 events and latest_seq tells it to rehydrate from the snapshot instead.
func TestCatchUpStopsAtTwoHundredEvents(t *testing.T) {
	b := newBackend(t)
	bout := b.newBout(t)
	s := openJam(t, b, bout)
	for trip := 1; trip <= 204; trip++ {
		b.command(t, s.sk2, bout, service.Command{Type: "advance_trip", Period: s.jam.State.Period, Jam: s.jam.State.Jam, Trip: trip})
	}
	var page service.EventPage
	getWith(t, b, "/api/bouts/"+bout+"/events?after_seq=0", map[string]string{"Authorization": "Bearer " + s.sk2}, &page)
	if len(page.Events) != 200 || page.Events[199].Seq != 200 || page.LatestSeq != 205 {
		t.Fatalf("catch-up should stop at 200 events and report latest_seq 205, got %d events, latest %d", len(page.Events), page.LatestSeq)
	}
}
