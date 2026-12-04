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
	resp, err := http.Get(b.api.URL + path)
	must(t, err)
	defer resp.Body.Close()
	if out != nil {
		must(t, json.NewDecoder(resp.Body).Decode(out))
	}
	return resp
}

// Story: a fan scans the halftime QR; the phone hydrates from one cacheable public snapshot carrying the live state and the bout's and tournament's active sponsors.
func TestSpectatorHydratesFromPublicSnapshotWithSponsorManifest(t *testing.T) {
	b := newBackend(t)
	ctx := context.Background()
	bout, tournament, code := "bout-"+randomID(), "tour-"+randomID(), "c"+randomID()
	must(t, b.svc.CreateBout(ctx, service.BoutSpec{
		ID: bout, ShortCode: code, TournamentID: tournament, LeagueID: "league-snap", SanctioningBody: "Flat Track Open",
		Ruleset: engine.StandardFlatTrackRules(),
	}))
	_, err := b.pool.Exec(ctx, `INSERT INTO sponsors (league_id, sponsor_id, name, tier, asset_key, click_url, active) VALUES
		('league-snap', 'sp-bout', 'Bout Bakery', 'banner', 'sponsors/league-snap/bakery.webp', 'https://bakery.example', TRUE),
		('league-snap', 'sp-tour', 'Tour Tires', 'presenting', 'sponsors/league-snap/tires.webp', NULL, TRUE),
		('league-snap', 'sp-off', 'Old Optics', 'ticker', 'sponsors/league-snap/optics.webp', NULL, FALSE)
		ON CONFLICT DO NOTHING`)
	must(t, err)
	_, err = b.pool.Exec(ctx, `INSERT INTO bout_sponsors (scope_id, sponsor_id, sort_order) VALUES ($1, 'sp-bout', 2), ($2, 'sp-tour', 1), ($1, 'sp-off', 0)`,
		bout, tournament)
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
	if len(snap.Sponsors) != 2 || snap.Sponsors[0].SponsorID != "sp-tour" || snap.Sponsors[1].SponsorID != "sp-bout" ||
		snap.Sponsors[1].AssetURL != "/sponsors/league-snap/bakery.webp" || snap.Sponsors[1].ClickURL != "https://bakery.example" {
		t.Fatalf("the manifest should list active bout and tournament sponsors in sort order, got %+v", snap.Sponsors)
	}
	if resp := get(t, b, "/api/bouts/no-such-code/public-snapshot", nil); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("an unknown bout code should be 404, got %d", resp.StatusCode)
	}
}

// Story: an arena display drops off Wi-Fi, reconnects, and replays exactly the deltas it missed from after_seq before resuming live.
func TestReconnectingClientCatchesUpExactlyThePublishedDeltas(t *testing.T) {
	b := newBackend(t)
	bout := b.newBout(t)
	s := openJam(t, b, bout)
	b.command(t, s.pbt, bout, service.Command{Type: "start_box_trip", Team: "away", SkaterID: "9", Penalties: 1})
	b.command(t, s.sk1, bout, service.Command{Type: "set_lead", Period: s.jam.State.Period, Jam: s.jam.State.Jam, Value: true})
	b.command(t, s.sbo, bout, service.Command{Type: "end_jam"})

	published, err := json.Marshal(b.pub.on("/bouts/" + bout + "/public"))
	must(t, err)
	var page service.EventPage
	if resp := get(t, b, "/api/bouts/"+bout+"/events?after_seq=0", &page); resp.StatusCode != http.StatusOK {
		t.Fatalf("catch-up should succeed, got %d", resp.StatusCode)
	}
	replayed, err := json.Marshal(page.Events)
	must(t, err)
	if string(replayed) != string(published) || page.LatestSeq != 4 {
		t.Fatalf("catch-up should return the published deltas verbatim\npublished %s\nreplayed  %s", published, replayed)
	}
	get(t, b, "/api/bouts/"+bout+"/events?after_seq=2", &page)
	if len(page.Events) != 2 || page.Events[0].Seq != 3 || page.Events[0].ActorRole != "sk1" || page.Events[1].Type != "end_jam" {
		t.Fatalf("catch-up should return only events after after_seq, got %+v", page.Events)
	}
	if resp := get(t, b, "/api/bouts/"+bout+"/events", nil); resp.StatusCode != http.StatusBadRequest {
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
	get(t, b, "/api/bouts/"+bout+"/events?after_seq=0", &page)
	if len(page.Events) != 200 || page.Events[199].Seq != 200 || page.LatestSeq != 205 {
		t.Fatalf("catch-up should stop at 200 events and report latest_seq 205, got %d events, latest %d", len(page.Events), page.LatestSeq)
	}
}
