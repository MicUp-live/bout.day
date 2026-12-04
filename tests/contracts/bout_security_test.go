package contracts

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"jamline/internal/engine"
	"jamline/internal/service"
)

func pinnedClock(t *testing.T) (*testClock, *backend) {
	t.Helper()
	clock := newTestClock()
	b := newBackendWith(t, func(c *service.Config, _ *service.HandlerConfig) { c.Now = clock.Now })
	return clock, b
}

// Story: the SBO laptop's clock drifts 20 seconds ahead; its tap is refused with a resync hint instead of committing a
// future timestamp, and a server-stamped tap after a slightly-ahead one is clamped forward rather than wedging the bout.
func TestSkewedTapsAreRefusedAndServerStampsNeverWedgeTheBout(t *testing.T) {
	clock, b := pinnedClock(t)
	bout := b.newBout(t)
	sbo := b.lockRole(t, bout, "sbo", "laptop-alex", "Alex")
	pbt := b.lockRole(t, bout, "pbt", "tablet-dee", "Dee")
	now := clock.Now().UnixMilli()

	resp, body := b.post(t, "/api/bouts/"+bout+"/commands", bearer(sbo), service.Command{Type: "start_jam", AtMs: now + 20_000})
	if resp.StatusCode != http.StatusUnprocessableEntity || body["error"] != "clock_skew" {
		t.Fatalf("a tap 20s ahead of server time must be refused, got %d %v", resp.StatusCode, body)
	}
	if count, _ := b.eventCount(t, bout); count != 0 {
		t.Fatalf("a skewed tap must not commit, got %d events", count)
	}
	jam := b.command(t, sbo, bout, service.Command{Type: "start_jam", AtMs: now + 10_000})
	seat := b.command(t, pbt, bout, service.Command{Type: "start_box_trip", Team: "home", SkaterID: "12", Penalties: 1})
	if seat.AtMs != jam.AtMs {
		t.Fatalf("a server-stamped command behind the last tap should clamp to it, got %d after %d", seat.AtMs, jam.AtMs)
	}
	if err := b.commandErr(pbt, bout, service.Command{Type: "start_box_trip", Team: "away", SkaterID: "7", Penalties: 1, AtMs: now}); err != nil {
		t.Fatalf("the box keeps working after a slightly-ahead tap, got %v", err)
	}
}

// Story: SK1 and SK2 share an outbox library that numbers keys from 1; their keys never collide, and a device whose lease
// was transferred cannot read back a cached result.
func TestIdempotencyKeysAreScopedByRoleAndFencedByLease(t *testing.T) {
	b := newBackend(t)
	bout := b.newBout(t)
	s := openJam(t, b, bout)
	p, j := s.jam.State.Period, s.jam.State.Jam
	ctx := context.Background()
	home, err := b.svc.ApplyCommand(ctx, s.sk1, bout, "key-1", service.Command{Type: "set_lead", Period: p, Jam: j, Value: yes})
	must(t, err)
	away, err := b.svc.ApplyCommand(ctx, s.sk2, bout, "key-1", service.Command{Type: "set_lost", Period: p, Jam: j, Value: yes})
	must(t, err)
	if home.Replayed || away.Replayed || home.Seq == away.Seq || !away.State.Teams.Away.Jam.Lost {
		t.Fatalf("the same key from two roles must apply twice, got %+v / %+v", home, away)
	}

	b.lockRole(t, bout, "sk1", "phone-spare", "Eve")
	if _, err := b.svc.ApplyCommand(ctx, s.sk1, bout, "key-1", service.Command{Type: "set_lead", Period: p, Jam: j, Value: yes}); !errors.Is(err, service.ErrStaleLease) {
		t.Fatalf("a fenced device must not replay its cached result, got %v", err)
	}
}

// Story: someone outside the rink scans a photo of the QR; without the join PIN their claim is refused, and a script cannot
// flood the Head NSO's approval queue.
func TestRoleRequestsNeedTheJoinPINAndPendingClaimsAreCapped(t *testing.T) {
	b := newBackend(t)
	bout := b.newBout(t)
	path := "/api/bouts/" + bout + "/role-requests"
	resp, body := b.post(t, path, nil, map[string]string{"role": "pbt", "device_id": "intruder", "official_name": "X", "join_pin": "000000"})
	if resp.StatusCode != http.StatusForbidden || body["error"] != "invalid_join_pin" {
		t.Fatalf("a wrong join PIN must be refused, got %d %v", resp.StatusCode, body)
	}
	for i := range 8 {
		_, err := b.svc.RequestRole(context.Background(), bout, service.RoleRequest{Role: "pbt", DeviceID: "dev-" + string(rune('a'+i)),
			OfficialName: "Volunteer", JoinPIN: joinPIN})
		must(t, err)
	}
	resp, body = b.post(t, path, nil, map[string]string{"role": "pbt", "device_id": "dev-z", "official_name": "Z", "join_pin": joinPIN})
	if resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("a ninth pending claim must be refused, got %d %v", resp.StatusCode, body)
	}
	if _, err := b.svc.RequestRole(context.Background(), bout, service.RoleRequest{Role: "pbt", DeviceID: "dev-a", OfficialName: "Volunteer", JoinPIN: joinPIN}); err != nil {
		t.Fatalf("a device already pending may re-request, got %v", err)
	}
}

// Story: the Head NSO laptop reloads and misses the role-request fan-out; the role-locks read restores the queue, while an
// NSO phone sees who holds each role but no other device's id.
func TestRoleLocksCatchUpIsScopedToTheViewer(t *testing.T) {
	b := newBackend(t)
	bout := b.newBout(t)
	sbo := b.lockRole(t, bout, "sbo", "laptop-alex", "Alex")
	_, err := b.svc.RequestRole(context.Background(), bout, service.RoleRequest{Role: "pbt", DeviceID: "tablet-dee", OfficialName: "Dee", JoinPIN: joinPIN})
	must(t, err)
	path := "/api/bouts/" + bout + "/role-locks"
	if resp := get(t, b, path, nil); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("role locks need an NSO token or the Head NSO login, got %d", resp.StatusCode)
	}
	type page struct {
		RoleLocks []service.RoleLockView `json:"role_locks"`
	}
	var hnso page
	getWith(t, b, path, map[string]string{hnsoHeader: "logged-in"}, &hnso)
	if len(hnso.RoleLocks) != 2 {
		t.Fatalf("the Head NSO should see the lock and the pending claim, got %+v", hnso)
	}
	var body page
	getWith(t, b, path, map[string]string{"Authorization": "Bearer " + sbo}, &body)
	nso := body.RoleLocks
	if len(nso) != 1 || nso[0].Role != "sbo" || nso[0].DeviceID != "laptop-alex" {
		t.Fatalf("an NSO should see only locked roles, with only its own device id, got %+v", nso)
	}
	b.lockRole(t, bout, "pbt", "tablet-dee", "Dee")
	body = page{}
	getWith(t, b, path, map[string]string{"Authorization": "Bearer " + sbo}, &body)
	if len(body.RoleLocks) != 2 {
		t.Fatalf("an NSO should see both locked roles, got %+v", body.RoleLocks)
	}
	for _, l := range body.RoleLocks {
		if l.Role == "pbt" && l.DeviceID != "" {
			t.Fatalf("an NSO must not learn another device's id, got %+v", l)
		}
	}
}

// Story: regulation ends; the Head NSO finalizes the bout, fans see it final, and every role token and claim is closed.
func TestFinalizingTheBoutClosesCommandsAndClaims(t *testing.T) {
	clock, b := pinnedClock(t)
	rules := engine.StandardFlatTrackRules()
	rules.Periods, rules.PeriodDurationMs = 1, 60_000
	bout := b.newBoutWith(t, rules)
	sbo := b.lockRole(t, bout, "sbo", "laptop-alex", "Alex")
	sk1 := b.lockRole(t, bout, "sk1", "phone-ben", "Ben")
	finalize := "/api/bouts/" + bout + "/finalize"
	hnso := map[string]string{hnsoHeader: "logged-in"}

	jam := b.command(t, sbo, bout, service.Command{Type: "start_jam"})
	b.command(t, sk1, bout, service.Command{Type: "advance_trip", Period: 1, Jam: jam.State.Jam, Trip: 1})
	b.command(t, sk1, bout, service.Command{Type: "set_trip_score", Period: 1, Jam: jam.State.Jam, Trip: 2, Points: service.TripPoints{BeforeStarPass: 4}})
	if resp, body := b.post(t, finalize, hnso, nil); resp.StatusCode != http.StatusConflict || body["error"] != "bout_not_over" {
		t.Fatalf("finalizing mid-period must be refused, got %d %v", resp.StatusCode, body)
	}
	clock.advance(61 * time.Second)
	ended := b.command(t, sbo, bout, service.Command{Type: "end_jam"})
	if ended.State.Phase != engine.PhaseRegulationEnded {
		ended = b.command(t, sbo, bout, service.Command{Type: "end_period"})
	}
	if ended.State.Phase != engine.PhaseRegulationEnded {
		t.Fatalf("the single short period should end regulation, got %s", ended.State.Phase)
	}
	if resp, _ := b.post(t, finalize, nil, nil); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("only the Head NSO may finalize, got %d", resp.StatusCode)
	}
	if resp, body := b.post(t, finalize, hnso, nil); resp.StatusCode != http.StatusOK || body["type"] != "bout_final" {
		t.Fatalf("the Head NSO should finalize the bout, got %d %v", resp.StatusCode, body)
	}
	var status string
	must(t, b.pool.QueryRow(context.Background(), `SELECT status FROM bouts WHERE bout_id = $1`, bout).Scan(&status))
	deltas := b.pub.on("/bouts/" + bout + "/public")
	if status != "final" || deltas[len(deltas)-1].(service.BoutFinalDelta).Score.Home != 4 {
		t.Fatalf("the bout should be final with the closing score published, got %q %+v", status, deltas[len(deltas)-1])
	}
	if resp, body := b.post(t, "/api/bouts/"+bout+"/commands", bearer(sbo), service.Command{Type: "clock_undo"}); resp.StatusCode != http.StatusGone {
		t.Fatalf("commands after finalize must be refused, got %d %v", resp.StatusCode, body)
	}
	if resp, _ := b.post(t, "/api/bouts/"+bout+"/role-requests", nil,
		map[string]string{"role": "pbt", "device_id": "late", "official_name": "Late", "join_pin": joinPIN}); resp.StatusCode != http.StatusGone {
		t.Fatalf("claims after finalize must be refused, got %d", resp.StatusCode)
	}
	if resp, _ := b.post(t, finalize, hnso, nil); resp.StatusCode != http.StatusGone {
		t.Fatalf("finalizing twice must be refused, got %d", resp.StatusCode)
	}
}

func rawPost(t *testing.T, b *backend, path, body string, headers map[string]string) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, b.api.URL+path, strings.NewReader(body))
	must(t, err)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := httpClient.Do(req)
	must(t, err)
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	must(t, err)
	return resp, string(raw)
}

// Story: a buggy client omits the value on set_lead or the time on a clock set, appends junk after the JSON, or sends a
// sloppy Authorization header; each is refused outright instead of meaning false, 0:00, or a guessed token.
func TestMalformedRequestsAreRefusedNotGuessed(t *testing.T) {
	b := newBackend(t)
	bout := b.newBout(t)
	s := openJam(t, b, bout)
	path := "/api/bouts/" + bout + "/commands"
	auth := bearer(s.sbo)
	auth["Content-Type"] = "application/json"
	cases := []struct {
		name, body string
		token      string
		status     int
	}{
		{"set_lead without value", `{"type":"set_lead","period":1,"jam":1}`, s.sk1, http.StatusBadRequest},
		{"set_period_clock without remaining_ms", `{"type":"set_period_clock"}`, s.sbo, http.StatusBadRequest},
		{"trailing JSON", `{"type":"end_jam"}{"type":"end_jam"}`, s.sbo, http.StatusBadRequest},
		{"unknown field", `{"type":"end_jam","extra":1}`, s.sbo, http.StatusBadRequest},
	}
	for _, c := range cases {
		h := bearer(c.token)
		resp, raw := rawPost(t, b, path, c.body, h)
		if resp.StatusCode != c.status || strings.Contains(raw, "json:") {
			t.Fatalf("%s: want %d with a sanitized message, got %d %s", c.name, c.status, resp.StatusCode, raw)
		}
	}
	for _, header := range []string{"Token " + s.sbo, "Bearer", "Bearer  " + s.sbo, s.sbo} {
		resp, _ := rawPost(t, b, path, `{"type":"end_jam"}`, map[string]string{"Authorization": header, "Idempotency-Key": randomID()})
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("Authorization %q must be refused, got %d", header[:min(len(header), 12)], resp.StatusCode)
		}
	}
	if resp := get(t, b, "/api/time", nil); resp.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal("API responses must carry nosniff")
	}
	if count, _ := b.eventCount(t, bout); count != 1 {
		t.Fatalf("no refused request may commit, got %d events", count)
	}
}

// Story: the operator rotates the token key mid-tournament; tokens already on NSO phones keep working until they expire,
// tokens signed with any other key are refused, and a weak key never boots the service.
func TestTokenKeysRotateWithoutLoggingOutTheCrew(t *testing.T) {
	clock := newTestClock()
	oldKey := []byte("old-key-0123456789abcdefghijklmnopqrstuv")
	newKey := []byte("new-key-0123456789abcdefghijklmnopqrstuv")
	b := newBackendWith(t, func(c *service.Config, _ *service.HandlerConfig) { c.TokenKey, c.Now = oldKey, clock.Now })
	bout := b.newBout(t)
	sbo := b.lockRole(t, bout, "sbo", "laptop-alex", "Alex")

	rotated, err := service.New(service.Config{Repo: b.repo, Broadcaster: b.pub, TokenKey: newKey, PreviousTokenKeys: [][]byte{oldKey}, Now: clock.Now})
	must(t, err)
	if _, err := rotated.ApplyCommand(context.Background(), sbo, bout, randomID(), service.Command{Type: "start_jam"}); err != nil {
		t.Fatalf("a token signed with the previous key should still verify, got %v", err)
	}
	stranger, err := service.New(service.Config{Repo: b.repo, Broadcaster: b.pub, TokenKey: newKey, Now: clock.Now})
	must(t, err)
	if _, err := stranger.ApplyCommand(context.Background(), sbo, bout, randomID(), service.Command{Type: "end_jam"}); !errors.Is(err, service.ErrInvalidToken) {
		t.Fatalf("a token signed with a retired key must be refused, got %v", err)
	}
	clock.advance(13 * time.Hour)
	if _, err := rotated.ApplyCommand(context.Background(), sbo, bout, randomID(), service.Command{Type: "end_jam"}); !errors.Is(err, service.ErrInvalidToken) {
		t.Fatalf("an expired token must be refused, got %v", err)
	}
	for _, weak := range [][]byte{nil, []byte("short"), make([]byte, 64), []byte(strings.Repeat("ab", 32))} {
		if _, err := service.New(service.Config{Repo: b.repo, Broadcaster: b.pub, TokenKey: weak}); !errors.Is(err, service.ErrWeakTokenKey) {
			t.Fatalf("a weak token key must be refused, got %v", err)
		}
	}
}

// Story: someone finds the raw execute-api URL; without the secret CloudFront adds, the API refuses them.
func TestDirectAPICallsWithoutTheOriginSecretAreRefused(t *testing.T) {
	b := newBackendWith(t, func(_ *service.Config, h *service.HandlerConfig) { h.OriginVerifySecret = "cf-secret" })
	if resp := get(t, b, "/api/time", nil); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("a request without X-Origin-Verify must be refused, got %d", resp.StatusCode)
	}
	if resp := getWith(t, b, "/api/time", map[string]string{"X-Origin-Verify": "wrong"}, nil); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("a wrong origin secret must be refused, got %d", resp.StatusCode)
	}
	if resp := getWith(t, b, "/api/time", map[string]string{"X-Origin-Verify": "cf-secret"}, nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("CloudFront's request should pass, got %d", resp.StatusCode)
	}
}

// Story: a league admin pastes a sponsor link that is really a script or another site's asset; the fan page never renders it.
func TestSponsorLinksCannotEscapeTheSiteOrRunScript(t *testing.T) {
	b := newBackend(t)
	ctx := context.Background()
	bout, code := "bout-"+randomID(), "c"+randomID()
	league := "league-" + randomID()
	must(t, b.svc.CreateBout(ctx, service.BoutSpec{ID: bout, ShortCode: code, LeagueID: league, Ruleset: engine.StandardFlatTrackRules(), JoinPIN: joinPIN}))
	_, err := b.pool.Exec(ctx, `INSERT INTO sponsors (league_id, sponsor_id, name, tier, asset_key, click_url, active) VALUES
		($1, 'ok', 'Fine', 'banner', 'sponsors/ok.webp', 'javascript:alert(1)', TRUE),
		($1, 'proto', 'Protocol', 'banner', '//evil.example/x.webp', NULL, TRUE),
		($1, 'dots', 'Dots', 'banner', 'sponsors/../../admin.webp', 'https://user:pw@evil.example', TRUE)`, league)
	must(t, err)
	_, err = b.pool.Exec(ctx, `INSERT INTO bout_sponsors (scope_id, sponsor_id, sort_order) VALUES ($1, 'ok', 0), ($1, 'proto', 1), ($1, 'dots', 2)`, bout)
	must(t, err)
	var snap service.PublicSnapshot
	get(t, b, "/api/bouts/"+code+"/public-snapshot", &snap)
	if len(snap.Sponsors) != 1 || snap.Sponsors[0].SponsorID != "ok" || snap.Sponsors[0].ClickURL != "" {
		t.Fatalf("only same-origin assets with http(s) links may render, got %+v", snap.Sponsors)
	}
}
