package contracts

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"jamline/internal/service"
)

// Story: a Head NSO registers with email and password only, gets an HttpOnly Secure SameSite=Lax cookie, reads /me, signs
// out, and signs back in; wrong passwords and unknown emails fail the same way.
func TestHeadNSOPasswordOnlyAccountLifecycle(t *testing.T) {
	b := newBackend(t)
	c := b.browser(t)
	email := "Head-" + randomID() + "@Example.org"
	r := c.post("/api/auth/register", map[string]string{"email": email, "password": ownerPassword})
	if r.status != http.StatusOK {
		t.Fatalf("register: %d %s", r.status, r.raw)
	}
	cookie := r.header.Get("Set-Cookie")
	for _, attr := range []string{service.SessionCookie + "=", "HttpOnly", "Secure", "SameSite=Lax", "Path=/"} {
		if !strings.Contains(cookie, attr) {
			t.Fatalf("session cookie %q lacks %s", cookie, attr)
		}
	}
	if me := c.get("/api/auth/me"); me.status != http.StatusOK || me.body["email"] != strings.ToLower(email) {
		t.Fatalf("me after register: %d %s", me.status, me.raw)
	}
	if dup := b.browser(t).post("/api/auth/register", map[string]string{"email": email, "password": ownerPassword}); dup.status != http.StatusConflict {
		t.Fatalf("duplicate email must conflict, got %d", dup.status)
	}
	if weak := b.browser(t).post("/api/auth/register", map[string]string{"email": "w" + randomID() + "@example.org", "password": "short"}); weak.status != http.StatusBadRequest {
		t.Fatalf("short password must be refused, got %d", weak.status)
	}
	if out := c.post("/api/auth/logout", map[string]string{}); out.status != http.StatusOK {
		t.Fatalf("logout: %d", out.status)
	}
	if me := c.get("/api/auth/me"); me.status != http.StatusUnauthorized {
		t.Fatalf("me after logout must be 401, got %d", me.status)
	}
	bad := c.post("/api/auth/login", map[string]string{"email": email, "password": ownerPassword + "x"})
	unknown := c.post("/api/auth/login", map[string]string{"email": "nobody-" + randomID() + "@example.org", "password": ownerPassword})
	if bad.status != http.StatusUnauthorized || unknown.status != http.StatusUnauthorized || bad.code() != unknown.code() {
		t.Fatalf("wrong password and unknown email must fail identically: %d/%s vs %d/%s", bad.status, bad.code(), unknown.status, unknown.code())
	}
	if in := c.post("/api/auth/login", map[string]string{"email": email, "password": ownerPassword}); in.status != http.StatusOK {
		t.Fatalf("login: %d %s", in.status, in.raw)
	}
	if me := c.get("/api/auth/me"); me.status != http.StatusOK {
		t.Fatalf("me after login: %d", me.status)
	}
}

// Story: a malicious page in another tab tries to drive the Head NSO's cookie: a cross-site Origin, a missing Origin, or a
// form-encoded body are all refused before anything changes.
func TestCookieMutationsRequireSameOriginJSON(t *testing.T) {
	b := newBackend(t)
	o := b.newOwner(t)
	path := "/api/teams"
	team := service.TeamInput{Name: "Forged"}
	cases := map[string]map[string]string{
		"cross-site origin": {"Sec-Fetch-Site": "cross-site", "Origin": "https://evil.example"},
		"no origin signal":  {"Sec-Fetch-Site": ""},
		"form body":         {"Content-Type": "application/x-www-form-urlencoded"},
	}
	for name, headers := range cases {
		if r := o.do(http.MethodPost, path, headers, team); r.status != http.StatusForbidden || r.code() != "CSRF_REJECTED" {
			t.Fatalf("%s: want 403 CSRF_REJECTED, got %d %s", name, r.status, r.raw)
		}
	}
	if r := o.do(http.MethodPost, "/api/auth/login", map[string]string{"Sec-Fetch-Site": "cross-site", "Origin": "https://evil.example"},
		map[string]string{"email": o.email, "password": ownerPassword}); r.status != http.StatusForbidden {
		t.Fatalf("cross-site login must be refused, got %d", r.status)
	}
	if r := o.do(http.MethodPost, path, map[string]string{"Sec-Fetch-Site": "", "Origin": b.api.URL}, team); r.status != http.StatusCreated {
		t.Fatalf("matching Origin without Sec-Fetch-Site must pass, got %d %s", r.status, r.raw)
	}
}

// Story: two leagues share one deployment. Each owner sees only their own teams and bouts; touching the other's bout by id
// looks exactly like a bout that does not exist.
func TestOwnersAreIsolatedByOwnerID(t *testing.T) {
	b := newBackend(t)
	alice, bob := b.newOwner(t), b.newOwner(t)
	bout := alice.newBout(t)
	var list struct {
		Bouts []service.BoutView `json:"bouts"`
	}
	bob.into(bob.get("/api/bouts"), &list)
	if len(list.Bouts) != 0 {
		t.Fatalf("bob must not see alice's bouts: %+v", list.Bouts)
	}
	for _, r := range []response{
		bob.get("/api/bouts/" + bout.ID),
		bob.get("/api/bouts/" + bout.ID + "/role-locks"),
		bob.post("/api/bouts/"+bout.ID+"/hnso-token", map[string]string{}),
		bob.post("/api/bouts/"+bout.ID+"/rotate-pin", map[string]string{}),
		bob.post("/api/bouts/"+bout.ID+"/finalize", map[string]string{}),
	} {
		if r.status != http.StatusNotFound {
			t.Fatalf("cross-owner access must be 404, got %d %s", r.status, r.raw)
		}
	}
	if r := bob.post("/api/bouts", service.BoutInput{HomeTeamID: alice.home.ID, AwayTeamID: bob.away.ID}); r.status != http.StatusNotFound {
		t.Fatalf("a bout may only use the owner's own teams, got %d", r.status)
	}
	if r := b.browser(t).get("/api/bouts"); r.status != http.StatusUnauthorized {
		t.Fatalf("anonymous dashboard must be 401, got %d", r.status)
	}
}

// Story: the Head NSO launches a bout from two saved teams; it gets a short code and join PIN, all seven stations are
// pre-seeded unlocked at epoch 1, both rosters are already loaded, and the bout starts scheduled.
func TestBoutCreationSeedsStationsRostersAndRuleset(t *testing.T) {
	b := newBackend(t)
	o := b.newOwner(t)
	var bout service.BoutView
	o.into(o.post("/api/bouts", map[string]any{
		"home_team_id": o.home.ID, "away_team_id": o.away.ID, "title": "Single Period Showcase", "venue": "Rink 2", "event_date": "2026-12-05",
		"sanctioning_body": "Any Body", "ruleset_id": "short-format", "ruleset_overrides": map[string]any{"Periods": 1, "PeriodDurationMs": 900000},
	}), &bout)
	if len(bout.ShortCode) != 6 || len(bout.JoinPIN) != 6 || bout.Status != "scheduled" {
		t.Fatalf("bout view: %+v", bout)
	}
	if n := b.count(t, `SELECT COUNT(*) FROM bout_role_leases WHERE bout_id = $1 AND active_device_id IS NULL AND lease_epoch = 1`, bout.ID); n != len(service.LeaseRoles) {
		t.Fatalf("want %d unlocked epoch-1 station leases, got %d", len(service.LeaseRoles), n)
	}
	if n := b.count(t, `SELECT COUNT(*) FROM bout_teams WHERE bout_id = $1`, bout.ID); n != 2 {
		t.Fatalf("want 2 bout_teams rows, got %d", n)
	}
	var snap service.PublicSnapshot
	o.into(o.get("/api/bouts/"+bout.ShortCode+"/public-snapshot"), &snap)
	if len(snap.Teams.Home.Roster) != 5 || len(snap.Teams.Away.Roster) != 5 || snap.Teams.Home.Name != "Home Rollers" || snap.SanctioningBody != "Any Body" {
		t.Fatalf("public snapshot teams: %+v", snap.Teams)
	}
	if snap.State.PeriodClock.BaseMs != 900000 {
		t.Fatalf("ruleset override did not reach the engine: %+v", snap.State.PeriodClock)
	}
	if r := o.post("/api/bouts", map[string]any{"home_team_id": o.home.ID, "away_team_id": o.away.ID, "ruleset_overrides": map[string]any{"Periods": 0}}); r.status != http.StatusBadRequest {
		t.Fatalf("an invalid ruleset must be refused, got %d", r.status)
	}
	if r := o.post("/api/bouts", map[string]any{"home_team_id": o.home.ID, "away_team_id": o.away.ID, "ruleset_overrides": map[string]any{"LeagueID": "x"}}); r.status != http.StatusBadRequest {
		t.Fatalf("unknown ruleset fields must be refused, got %d", r.status)
	}
}

type fakeObjects struct{ keys []string }

func (f *fakeObjects) PresignSponsorUpload(_ context.Context, key, contentType string, maxBytes int64) (service.PresignedPost, error) {
	f.keys = append(f.keys, key)
	return service.PresignedPost{URL: "https://bucket.example/", AssetKey: key, Fields: map[string]string{"key": key, "Content-Type": contentType}}, nil
}

func (f *fakeObjects) PresignStatsbookDownload(_ context.Context, key string) (string, error) {
	return "https://private.example/" + key + "?sig", nil
}

// Story: the Head NSO uploads a raster sponsor logo and places it on a bout; the upload key is always under their own
// sponsors/{owner_id}/ prefix, SVGs and foreign prefixes are refused, click URLs must be http(s), and the spectator
// manifest lists only the placed, active sponsor.
func TestSponsorsAreOwnerPrefixedRasterAssets(t *testing.T) {
	objs := &fakeObjects{}
	b := newBackendWith(t, func(c *service.Config, _ *service.HandlerConfig) { c.Objects = objs })
	o := b.newOwner(t)
	var me service.User
	o.into(o.get("/api/auth/me"), &me)
	var up service.PresignedPost
	o.into(o.post("/api/sponsors/upload-url", map[string]any{"content_type": "image/webp", "content_length": 50000}), &up)
	if !strings.HasPrefix(up.AssetKey, "sponsors/"+me.ID+"/") || !strings.HasSuffix(up.AssetKey, ".webp") {
		t.Fatalf("upload key %q must sit under sponsors/%s/", up.AssetKey, me.ID)
	}
	if r := o.post("/api/sponsors/upload-url", map[string]any{"content_type": "image/svg+xml", "content_length": 500}); r.status != http.StatusBadRequest {
		t.Fatalf("svg uploads must be refused, got %d", r.status)
	}
	if r := o.post("/api/sponsors/upload-url", map[string]any{"content_type": "image/png", "content_length": 50 << 20}); r.status != http.StatusBadRequest {
		t.Fatalf("oversized uploads must be refused, got %d", r.status)
	}
	for _, bad := range []service.SponsorInput{
		{Name: "X", Tier: "banner", AssetKey: "sponsors/u_other/abcdef0123.png"},
		{Name: "X", Tier: "banner", AssetKey: up.AssetKey, ClickURL: "javascript:alert(1)"},
		{Name: "X", Tier: "billboard", AssetKey: up.AssetKey},
	} {
		if r := o.post("/api/sponsors", bad); r.status != http.StatusBadRequest {
			t.Fatalf("sponsor %+v must be refused, got %d", bad, r.status)
		}
	}
	var sp service.SponsorView
	o.into(o.post("/api/sponsors", service.SponsorInput{Name: "Wheel Co", Tier: "intermission", AssetKey: up.AssetKey, ClickURL: "https://wheels.example"}), &sp)
	bout := o.newBout(t)
	if r := o.do(http.MethodPut, "/api/bouts/"+bout.ID+"/sponsors", nil, map[string]any{"sponsor_ids": []string{sp.SponsorID}}); r.status != http.StatusOK {
		t.Fatalf("place sponsor: %d %s", r.status, r.raw)
	}
	var snap service.PublicSnapshot
	o.into(b.browser(t).get("/api/bouts/"+bout.ShortCode+"/public-snapshot"), &snap)
	if len(snap.Sponsors) != 1 || snap.Sponsors[0].AssetURL != "/"+up.AssetKey || snap.Sponsors[0].ClickURL != "https://wheels.example" {
		t.Fatalf("sponsor manifest: %+v", snap.Sponsors)
	}
	if r := o.do(http.MethodDelete, "/api/sponsors/"+sp.SponsorID, nil, nil); r.status != http.StatusOK {
		t.Fatalf("delete sponsor: %d %s", r.status, r.raw)
	}
	o.into(b.browser(t).get("/api/bouts/"+bout.ShortCode+"/public-snapshot"), &snap)
	if len(snap.Sponsors) != 0 {
		t.Fatalf("deleted sponsor must leave the manifest: %+v", snap.Sponsors)
	}
	if r := b.newOwner(t).do(http.MethodDelete, "/api/sponsors/"+sp.SponsorID, nil, nil); r.status != http.StatusNotFound {
		t.Fatalf("another owner cannot delete the sponsor, got %d", r.status)
	}
}
