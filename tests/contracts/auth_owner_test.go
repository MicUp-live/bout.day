package contracts

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"jamline/internal/service"
	"jamline/internal/store"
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
	if me := c.get("/api/auth/me"); me.status != http.StatusOK || me.body["username"] != strings.ToLower(email) {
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

func TestAuthCookieTransportPolicy(t *testing.T) {
	for _, tc := range []struct {
		name   string
		origin string
		secure bool
	}{
		{"hosted HTTPS", "https://bout.day", true},
		{"explicit local HTTP", "http://localhost", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBackendWith(t, func(_ *service.Config, h *service.HandlerConfig) {
				h.SiteOrigin = tc.origin
				h.InsecureCookies = !tc.secure
			})
			browser := b.browser(t)
			credentials := map[string]string{"email": "cookie-" + randomID() + "@example.org", "password": ownerPassword}
			body := map[string]string{}
			assertCookie := func(r response, status int, name, path string, cleared bool) {
				t.Helper()
				assertTransportCookie(t, r, status, name, path, tc.secure, cleared)
			}

			assertCookie(browser.post("/api/auth/register", credentials), http.StatusOK, service.SessionCookie, "/", false)
			if me := browser.get("/api/auth/me"); me.status != http.StatusOK {
				t.Fatalf("session cookie must authenticate over %s: %d %s", tc.origin, me.status, me.raw)
			}
			const passkeyPath = "/api/auth/passkeys"
			assertCookie(browser.post(passkeyPath+"/register/options", body), http.StatusOK, service.WebAuthnCookie, passkeyPath, false)
			assertCookie(browser.post(passkeyPath+"/register/verify", body), http.StatusBadRequest, service.WebAuthnCookie, passkeyPath, true)

			assertCookie(browser.post("/api/auth/logout", body), http.StatusOK, service.SessionCookie, "/", true)
			if me := browser.get("/api/auth/me"); me.status != http.StatusUnauthorized {
				t.Fatalf("session cookie must be cleared after logout, got %d", me.status)
			}
			assertCookie(browser.post(passkeyPath+"/login/options", body), http.StatusOK, service.WebAuthnCookie, passkeyPath, false)
			assertCookie(browser.post(passkeyPath+"/login/verify", body), http.StatusBadRequest, service.WebAuthnCookie, passkeyPath, true)
		})
	}
}

func assertTransportCookie(t *testing.T, r response, status int, name, path string, secure, cleared bool) {
	t.Helper()
	if r.status != status {
		t.Fatalf("want %d, got %d %s", status, r.status, r.raw)
	}
	cookie := responseCookie(t, r, name)
	if cookie.Name != name || cookie.Path != path || cookie.Secure != secure ||
		!cookie.HttpOnly || cookie.SameSite != http.SameSiteLaxMode {
		t.Fatalf("want %s cookie with path %s, Secure=%t, HttpOnly and SameSite=Lax, got %s",
			name, path, secure, cookie)
	}
	if cleared {
		if cookie.MaxAge >= 0 || cookie.Value != "" {
			t.Fatalf("%s cookie must be cleared", name)
		}
		return
	}
	if cookie.MaxAge <= 0 || cookie.Value == "" {
		t.Fatalf("%s cookie must carry a value and a positive lifetime", name)
	}
}

func responseCookie(t *testing.T, r response, name string) *http.Cookie {
	t.Helper()
	for _, c := range (&http.Response{Header: r.header}).Cookies() {
		if c.Name == name {
			return c
		}
	}
	t.Fatalf("response sets no %s cookie: %v", name, r.header.Values("Set-Cookie"))
	return nil
}

// assertHintPairedWithSession checks one auth response's signed_in cookie against its session cookie: same attributes
// except HttpOnly, and either set with a positive lifetime or cleared.
func assertHintPairedWithSession(t *testing.T, step string, r response, secure, cleared bool) {
	t.Helper()
	if r.status != http.StatusOK {
		t.Fatalf("%s: %d %s", step, r.status, r.raw)
	}
	session := responseCookie(t, r, service.SessionCookie)
	hint := responseCookie(t, r, service.SignedInCookie)
	if hint.HttpOnly || hint.Secure != session.Secure || hint.Secure != secure ||
		hint.Path != session.Path || hint.SameSite != session.SameSite ||
		hint.MaxAge != session.MaxAge || !hint.Expires.Equal(session.Expires) {
		t.Fatalf("%s: signed_in must match the session cookie except HttpOnly: hint %s, session %s", step, hint, session)
	}
	if cleared && (hint.MaxAge >= 0 || hint.Value != "") {
		t.Fatalf("%s: signed_in must be cleared, got %s", step, hint)
	}
	if !cleared && (hint.Value != "1" || hint.MaxAge <= 0) {
		t.Fatalf("%s: signed_in must be 1 with a positive lifetime, got %s", step, hint)
	}
}

// Story: every sign-in sets a script-readable signed_in=1 hint cookie with the session cookie's transport attributes and
// lifetime, and every sign-out (logout, account deletion) clears both, so the homepage can tell signed-in browsers apart
// without reading the HttpOnly session cookie.
func TestSignedInHintCookieFollowsSessionCookie(t *testing.T) {
	for _, tc := range []struct {
		name   string
		secure bool
	}{
		{"hosted HTTPS", true},
		{"explicit local HTTP", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBackendWith(t, func(_ *service.Config, h *service.HandlerConfig) {
				h.InsecureCookies = !tc.secure
			})
			browser := b.browser(t)
			username := "hint-" + randomID()
			credentials := map[string]string{"username": username, "password": ownerPassword}

			assertHintPairedWithSession(t, "register", browser.post("/api/auth/register", credentials), tc.secure, false)
			assertHintPairedWithSession(t, "logout", browser.post("/api/auth/logout", map[string]string{}), tc.secure, true)
			assertHintPairedWithSession(t, "login", browser.post("/api/auth/login", credentials), tc.secure, false)
			deleted := browser.do(http.MethodDelete, "/api/auth/me", nil, map[string]string{"confirm_username": username})
			assertHintPairedWithSession(t, "account deletion", deleted, tc.secure, true)
		})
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

type fakeObjects struct {
	keys      []string
	deleted   []string
	templates map[string][]byte
}

func (f *fakeObjects) PresignSponsorUpload(_ context.Context, key, contentType string, maxBytes int64) (service.PresignedPost, error) {
	f.keys = append(f.keys, key)
	return service.PresignedPost{URL: "https://bucket.example/", AssetKey: key, Fields: map[string]string{"key": key, "Content-Type": contentType}}, nil
}

func (f *fakeObjects) DeleteSponsorAsset(_ context.Context, key string) error {
	f.deleted = append(f.deleted, key)
	return nil
}

func (f *fakeObjects) PresignStatsbookDownload(_ context.Context, key string) (string, error) {
	return "https://private.example/" + key + "?sig", nil
}

func (f *fakeObjects) DeleteStatsbookExport(ctx context.Context, key string) error {
	return f.DeleteSponsorAsset(ctx, key)
}

func (f *fakeObjects) PutStatsbookTemplate(_ context.Context, key string, body []byte) error {
	if f.templates == nil {
		f.templates = map[string][]byte{}
	}
	f.templates[key] = append([]byte(nil), body...)
	return nil
}

func (f *fakeObjects) DeleteStatsbookTemplate(_ context.Context, key string) error {
	delete(f.templates, key)
	f.deleted = append(f.deleted, key)
	return nil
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

// Story: saved team rosters allow up to 64 skaters (supporting non-standard rulesets or unlimited rosters), and bout
// creation or a ruleset swap never rejects a roster for exceeding the ruleset's advisory max_roster_size.
func TestSavedTeamRosterAllowsAboveStandardLimitUpTo64(t *testing.T) {
	b := newBackend(t)
	o := b.newOwner(t)
	skaters := make([]service.SkaterInput, 20)
	for i := range skaters {
		skaters[i] = service.SkaterInput{Number: fmt.Sprintf("%02d", i+1), Name: fmt.Sprintf("Skater %d", i+1)}
	}
	var bigTeam service.TeamView
	o.into(o.post("/api/teams", service.TeamInput{Name: "Large League", ColorHex: "#123456", Skaters: skaters}), &bigTeam)
	if len(bigTeam.Skaters) != 20 {
		t.Fatalf("expected 20 saved skaters, got %d", len(bigTeam.Skaters))
	}
	skaters = append(skaters, service.SkaterInput{Number: "21", Name: "Skater 21"})
	o.into(o.do(http.MethodPut, "/api/teams/"+bigTeam.ID+"/roster", nil, map[string]any{"skaters": skaters}), &bigTeam)
	if len(bigTeam.Skaters) != 21 {
		t.Fatalf("expected 21 updated skaters, got %d", len(bigTeam.Skaters))
	}
	tooMany := make([]service.SkaterInput, 65)
	for i := range tooMany {
		tooMany[i] = service.SkaterInput{Number: fmt.Sprintf("%d", i+1), Name: "X"}
	}
	if r := o.post("/api/teams", service.TeamInput{Name: "Too Many", ColorHex: "#123456", Skaters: tooMany}); r.status != http.StatusBadRequest {
		t.Fatalf("saved team above 64 skaters must be rejected, got %d", r.status)
	}
	r := o.post("/api/bouts", map[string]any{"home_team_id": bigTeam.ID, "away_team_id": o.away.ID})
	if r.status != http.StatusCreated {
		t.Fatalf("bout creation should accept 21-skater roster without hard MaxRosterSize lockout, got %d %s", r.status, r.raw)
	}
	var bout service.BoutView
	o.into(r, &bout)
	if r := o.do(http.MethodPut, "/api/bouts/"+bout.ID, nil, map[string]any{"ruleset_id": "sevens"}); r.status != http.StatusOK {
		t.Fatalf("switching to Sevens (max_roster_size 7) must behave like creation and keep the roster, got %d %s", r.status, r.raw)
	}
}

// Story: an HNSO who sets up a bout can share full HNSO Hub access with another bout.day account by email,
// and revoke that Co-HNSO access at any time.
func TestOwnerCanShareHNSOAccessWithCoHNSO(t *testing.T) {
	b := newBackend(t)
	owner := b.newOwner(t)
	co := b.newOwner(t)
	bout := owner.newBout(t)

	if r := owner.post("/api/bouts/"+bout.ID+"/co-hnsos", map[string]string{"email": "missing-" + randomID() + "@example.org"}); r.status != http.StatusNotFound {
		t.Fatalf("unknown email must 404, got %d %s", r.status, r.raw)
	}
	if r := owner.post("/api/bouts/"+bout.ID+"/co-hnsos", map[string]string{"email": owner.email}); r.status != http.StatusBadRequest {
		t.Fatalf("owner cannot add self as co-HNSO, got %d %s", r.status, r.raw)
	}

	var added service.CoHNSOView
	owner.into(owner.post("/api/bouts/"+bout.ID+"/co-hnsos", map[string]string{"email": co.email}), &added)
	if added.UserID == "" || added.Username != co.email {
		t.Fatalf("unexpected CoHNSOView: %+v", added)
	}

	var list struct {
		CoHNSOs []service.CoHNSOView `json:"co_hnsos"`
	}
	owner.into(owner.get("/api/bouts/"+bout.ID+"/co-hnsos"), &list)
	if len(list.CoHNSOs) != 1 || list.CoHNSOs[0].UserID != added.UserID {
		t.Fatalf("expected 1 co-HNSO, got %+v", list.CoHNSOs)
	}

	assertCoHNSOBoutAccess(t, co, bout.ID)

	if r := owner.do(http.MethodDelete, "/api/bouts/"+bout.ID+"/co-hnsos/"+added.UserID, nil, nil); r.status != http.StatusOK {
		t.Fatalf("owner must remove co-HNSO, got %d %s", r.status, r.raw)
	}
	if r := co.get("/api/bouts/" + bout.ID + "/role-locks"); r.status != http.StatusNotFound {
		t.Fatalf("removed co-HNSO must lose access, got %d %s", r.status, r.raw)
	}
}

func assertCoHNSOBoutAccess(t *testing.T, co *owner, boutID string) {
	t.Helper()
	var coBouts struct {
		Bouts []service.BoutView `json:"bouts"`
	}
	co.into(co.get("/api/bouts"), &coBouts)
	foundShared := false
	for _, bv := range coBouts.Bouts {
		if bv.ID == boutID && bv.Shared {
			foundShared = true
		}
	}
	if !foundShared {
		t.Fatalf("co-HNSO must see shared bout on Dashboard with shared=true, got %+v", coBouts.Bouts)
	}
	assertDoStatus(t, co, http.MethodGet, "/api/bouts/"+boutID+"/role-locks", nil, http.StatusOK)
	assertDoStatus(t, co, http.MethodPost, "/api/bouts/"+boutID+"/hnso-token", map[string]any{}, http.StatusOK)
	assertDoStatus(t, co, http.MethodPost, "/api/bouts/"+boutID+"/rotate-pin", map[string]any{}, http.StatusOK)
}

func assertDoStatus(t *testing.T, c interface {
	do(string, string, map[string]string, any) response
}, method, path string, body any, wantStatus int) {
	t.Helper()
	if r := c.do(method, path, nil, body); r.status != wantStatus {
		t.Fatalf("%s %s: want %d, got %d %s", method, path, wantStatus, r.status, r.raw)
	}
}

type collisionRepo struct {
	store.Repository
	collisionsRemaining int
	codes               []string
}

type collisionTx struct {
	store.Tx
	parent *collisionRepo
}

func (r *collisionRepo) WithTx(ctx context.Context, fn func(context.Context, store.Tx) error) error {
	return r.Repository.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		return fn(ctx, collisionTx{Tx: tx, parent: r})
	})
}

func (tx collisionTx) InsertBout(ctx context.Context, b store.Bout) error {
	tx.parent.codes = append(tx.parent.codes, b.ShortCode)
	if tx.parent.collisionsRemaining > 0 {
		tx.parent.collisionsRemaining--
		return store.ErrDuplicateShortCode
	}
	return tx.Tx.InsertBout(ctx, b)
}

// Story: CreateBout retries with a fresh short code if InsertBout encounters a short_code unique collision.
func TestCreateBoutRetriesOnShortCodeCollision(t *testing.T) {
	b := newBackend(t)
	repo := &collisionRepo{Repository: b.repo, collisionsRemaining: 2}
	svc, err := service.New(service.Config{
		Repo:        repo,
		Broadcaster: b.pub,
		TokenKey:    []byte(randomID() + randomID() + randomID()),
	})
	must(t, err)
	u, err := svc.Register(context.Background(), "retry-"+randomID()+"@example.org", ownerPassword)
	must(t, err)
	sess := service.Session{UserID: u.ID}
	home, err := svc.CreateTeam(context.Background(), sess, service.TeamInput{Name: "Home", ColorHex: "#111111"})
	must(t, err)
	away, err := svc.CreateTeam(context.Background(), sess, service.TeamInput{Name: "Away", ColorHex: "#222222"})
	must(t, err)
	bout, err := svc.CreateBout(context.Background(), sess, service.BoutInput{HomeTeamID: home.ID, AwayTeamID: away.ID, Title: "Retry Bout"})
	must(t, err)
	if len(repo.codes) != 3 || bout.ShortCode != repo.codes[2] {
		t.Fatalf("expected 3 attempts ending with %q, got %v", bout.ShortCode, repo.codes)
	}
}

// Story: registration rejects mismatched password confirmation, signed-in Head NSOs can change their password,
// and one-time recovery codes let an account recover access without outbound email while burning each code once.
func TestRegistrationConfirmPasswordChangeAndAccountRecovery(t *testing.T) {
	b := newBackend(t)
	c := b.browser(t)
	email := "recover-" + randomID() + "@example.org"

	assertDoStatus(t, c, http.MethodPost, "/api/auth/register", map[string]string{
		"email": email, "password": ownerPassword, "password_confirm": ownerPassword + "!",
	}, http.StatusBadRequest)
	assertDoStatus(t, c, http.MethodPost, "/api/auth/register", map[string]string{
		"email": email, "password": ownerPassword, "password_confirm": ownerPassword,
	}, http.StatusOK)

	// Change password validation and happy path.
	assertDoStatus(t, c, http.MethodPost, "/api/auth/password", map[string]string{
		"current_password": "wrong-password-123", "new_password": "brand-new-password-123", "new_password_confirm": "brand-new-password-123",
	}, http.StatusUnauthorized)
	assertDoStatus(t, c, http.MethodPost, "/api/auth/password", map[string]string{
		"current_password": ownerPassword, "new_password": "brand-new-password-123", "new_password_confirm": "different-password-123",
	}, http.StatusBadRequest)
	newPw := "updated-horse-battery-staple"
	assertDoStatus(t, c, http.MethodPost, "/api/auth/password", map[string]string{
		"current_password": ownerPassword, "new_password": newPw, "new_password_confirm": newPw,
	}, http.StatusOK)

	// Generate one-time recovery codes.
	var status struct {
		Remaining int `json:"remaining"`
	}
	c.into(c.get("/api/auth/recovery-codes"), &status)
	if status.Remaining != 0 {
		t.Fatalf("fresh user should have 0 recovery codes, got %d", status.Remaining)
	}
	var gen struct {
		Codes     []string `json:"codes"`
		Remaining int      `json:"remaining"`
	}
	c.into(c.post("/api/auth/recovery-codes/regenerate", map[string]any{}), &gen)
	if len(gen.Codes) != 8 || gen.Remaining != 8 {
		t.Fatalf("expected 8 recovery codes, got %+v", gen)
	}

	// Sign out and recover account with one code (formatted without dashes/lowercase to verify normalization).
	if r := c.post("/api/auth/logout", map[string]any{}); r.status != http.StatusOK {
		t.Fatalf("logout: %d", r.status)
	}
	badCode := c.post("/api/auth/recover", map[string]string{
		"email": email, "recovery_code": "AAAA-BBBB-CCCC", "new_password": "recovered-password-999", "new_password_confirm": "recovered-password-999",
	})
	unknownUser := c.post("/api/auth/recover", map[string]string{
		"email": "missing-" + randomID() + "@example.org", "recovery_code": gen.Codes[0], "new_password": "recovered-password-999", "new_password_confirm": "recovered-password-999",
	})
	if badCode.status != http.StatusUnauthorized || unknownUser.status != http.StatusUnauthorized || badCode.code() != unknownUser.code() {
		t.Fatalf("invalid recovery code and unknown email must fail identically: %d/%s vs %d/%s", badCode.status, badCode.code(), unknownUser.status, unknownUser.code())
	}

	recoveredPw := "recovered-horse-battery-99"
	rawCode := strings.ToLower(strings.ReplaceAll(gen.Codes[0], "-", ""))
	if r := c.post("/api/auth/recover", map[string]string{
		"email": email, "recovery_code": rawCode, "new_password": recoveredPw, "new_password_confirm": recoveredPw,
	}); r.status != http.StatusOK {
		t.Fatalf("account recovery must succeed and sign in, got %d %s", r.status, r.raw)
	}
	c.into(c.get("/api/auth/recovery-codes"), &status)
	if status.Remaining != 7 {
		t.Fatalf("expected 7 remaining recovery codes after one use, got %d", status.Remaining)
	}
	// Reusing the consumed recovery code must fail.
	if r := b.browser(t).post("/api/auth/recover", map[string]string{
		"email": email, "recovery_code": gen.Codes[0], "new_password": "another-password-999", "new_password_confirm": "another-password-999",
	}); r.status != http.StatusUnauthorized {
		t.Fatalf("reused recovery code must 401, got %d %s", r.status, r.raw)
	}
	// Old password must fail; recovered password must work.
	if r := b.browser(t).post("/api/auth/login", map[string]string{"email": email, "password": newPw}); r.status != http.StatusUnauthorized {
		t.Fatalf("pre-recovery password must fail, got %d", r.status)
	}
	if r := b.browser(t).post("/api/auth/login", map[string]string{"email": email, "password": recoveredPw}); r.status != http.StatusOK {
		t.Fatalf("recovered password must sign in, got %d %s", r.status, r.raw)
	}
}

// Story: a signed-in Head NSO inspects and manages passkeys from their profile, starts WebAuthn registration and
// discoverable login ceremonies with server-issued RP IDs and challenges, and cannot rename or delete another user's passkeys.
func TestPasskeyCeremonyOptionsAndManagementIsolation(t *testing.T) {
	b := newBackendWith(t, func(_ *service.Config, h *service.HandlerConfig) {
		h.SiteOrigin = "https://bout.day"
	})
	alice := b.newOwner(t)
	bob := b.newOwner(t)

	assertPasskeyCeremonyOptions(t, b, alice)
	assertPasskeyManagementIsolation(t, b, alice, bob)
	assertPasskeyMutationsRejectCSRF(t, b, alice)
	assertExpiredWebAuthnChallengeIsDeleted(t, b)
	assertIPHostRelyingPartyIsRejected(t)
	assertRecoveryAttemptsAreRateLimited(t, b)
}

func assertPasskeyCeremonyOptions(t *testing.T, b *backend, alice *owner) {
	t.Helper()
	var list service.PasskeyList
	alice.into(alice.get("/api/auth/passkeys"), &list)
	if list.RPID == "" || list.UserID == "" || strings.Contains(list.UserID, "=") || len(list.Passkeys) != 0 {
		t.Fatalf("initial passkey list must include rp_id and unpadded base64url user_id: %+v", list)
	}

	regOpts := alice.post("/api/auth/passkeys/register/options", map[string]any{})
	if regOpts.status != http.StatusOK || regOpts.body["challenge"] == nil {
		t.Fatalf("passkey register options failed: %d %s", regOpts.status, regOpts.raw)
	}
	if !strings.Contains(regOpts.header.Get("Set-Cookie"), service.WebAuthnCookie+"=") {
		t.Fatalf("register options must set %s cookie, got %q", service.WebAuthnCookie, regOpts.header.Get("Set-Cookie"))
	}

	loginOpts := b.browser(t).post("/api/auth/passkeys/login/options", map[string]any{})
	if loginOpts.status != http.StatusOK || loginOpts.body["challenge"] == nil || loginOpts.body["rpId"] == nil {
		t.Fatalf("passkey login options failed: %d %s", loginOpts.status, loginOpts.raw)
	}

	// Verify with missing challenge cookie must be rejected.
	assertDoStatus(t, b.browser(t), http.MethodPost, "/api/auth/passkeys/login/verify", map[string]any{}, http.StatusBadRequest)
}

func assertPasskeyManagementIsolation(t *testing.T, b *backend, alice, bob *owner) {
	t.Helper()
	var list service.PasskeyList
	// Seed a passkey for Alice to verify list/rename/delete and cross-owner isolation.
	var me service.User
	alice.into(alice.get("/api/auth/me"), &me)
	credID := "dGVzdC1jcmVkLTE"
	must(t, b.repo.WithTx(context.Background(), func(ctx context.Context, tx store.Tx) error {
		return tx.InsertPasskey(ctx, store.UserPasskey{
			CredentialID:   credID,
			UserID:         me.ID,
			Name:           "MacBook Touch ID",
			AAGUID:         "fbfc3007-154e-4ecc-8c0b-6e020557d7bd",
			CredentialJSON: `{}`,
			CreatedAt:      time.Now().UTC(),
		})
	}))

	alice.into(alice.get("/api/auth/passkeys"), &list)
	if len(list.Passkeys) != 1 || list.Passkeys[0].ID != credID || list.Passkeys[0].Name != "MacBook Touch ID" {
		t.Fatalf("unexpected passkey list: %+v", list)
	}
	assertDoStatus(t, bob, http.MethodPut, "/api/auth/passkeys/"+credID, map[string]string{"name": "Hijacked"}, http.StatusNotFound)
	assertDoStatus(t, bob, http.MethodDelete, "/api/auth/passkeys/"+credID, nil, http.StatusNotFound)
	assertDoStatus(t, alice, http.MethodPut, "/api/auth/passkeys/"+credID, map[string]string{"name": "Studio Laptop"}, http.StatusOK)
	alice.into(alice.get("/api/auth/passkeys"), &list)
	if len(list.Passkeys) != 1 || list.Passkeys[0].Name != "Studio Laptop" {
		t.Fatalf("renamed passkey not persisted: %+v", list)
	}
	assertDoStatus(t, alice, http.MethodDelete, "/api/auth/passkeys/"+credID, nil, http.StatusOK)
	alice.into(alice.get("/api/auth/passkeys"), &list)
	if len(list.Passkeys) != 0 {
		t.Fatalf("deleted passkey must disappear: %+v", list)
	}
}

func assertPasskeyMutationsRejectCSRF(t *testing.T, b *backend, alice *owner) {
	t.Helper()
	// Cross-site CSRF must be rejected on passkey and recovery mutations.
	csrfHeaders := map[string]string{"Sec-Fetch-Site": "cross-site", "Origin": "https://evil.example"}
	if r := alice.do(http.MethodPost, "/api/auth/passkeys/register/options", csrfHeaders, map[string]any{}); r.status != http.StatusForbidden || r.code() != "CSRF_REJECTED" {
		t.Fatalf("cross-site passkey options must 403 CSRF_REJECTED, got %d %s", r.status, r.raw)
	}
	if r := b.browser(t).do(http.MethodPost, "/api/auth/recover", csrfHeaders, map[string]string{
		"email": alice.email, "recovery_code": "AAAA-BBBB-CCCC", "new_password": "new-password-123456",
	}); r.status != http.StatusForbidden || r.code() != "CSRF_REJECTED" {
		t.Fatalf("cross-site recover must 403 CSRF_REJECTED, got %d %s", r.status, r.raw)
	}
}

func assertExpiredWebAuthnChallengeIsDeleted(t *testing.T, b *backend) {
	t.Helper()
	// Expired WebAuthn challenge must be rejected AND deleted from the table.
	expID := "wac_expired_" + randomID()
	must(t, b.repo.WithTx(context.Background(), func(ctx context.Context, tx store.Tx) error {
		return tx.InsertWebAuthnChallenge(ctx, store.WebAuthnChallenge{
			ChallengeID: expID,
			Purpose:     "login",
			SessionJSON: `{}`,
			ExpiresAt:   time.Now().UTC().Add(-time.Minute),
		}, time.Now().UTC().Add(-2*time.Minute))
	}))
	expResp := b.browser(t).do(http.MethodPost, "/api/auth/passkeys/login/verify",
		map[string]string{"Cookie": service.WebAuthnCookie + "=" + expID},
		map[string]any{
			"id": "dGVzdA", "rawId": "dGVzdA", "type": "public-key",
			"response": map[string]string{
				"authenticatorData": "SZYN5YgOjGh0NBcPZHZgW4_krrmihjLHmVzzuoMdl2MBAAAAAQ",
				"clientDataJSON":    "eyJ0eXBlIjoid2ViYXV0aG4uZ2V0IiwiY2hhbGxlbmdlIjoiZEdWemRBIiwib3JpZ2luIjoiaHR0cHM6Ly9ib3V0LmRheSJ9",
				"signature":         "dGVzdA",
			},
		})
	if expResp.status != http.StatusBadRequest {
		t.Fatalf("expired challenge must 400, got %d %s", expResp.status, expResp.raw)
	}
	if n := b.count(t, `SELECT COUNT(*) FROM webauthn_challenges WHERE challenge_id = $1`, expID); n != 0 {
		t.Fatalf("expired challenge must be deleted after consumption attempt, still found %d rows", n)
	}
}

func assertIPHostRelyingPartyIsRejected(t *testing.T) {
	t.Helper()
	// Plain IP host (no SiteOrigin) must be rejected cleanly with 400 rather than 500.
	ipBackend := newBackend(t)
	ipOwner := ipBackend.newOwner(t)
	if r := ipOwner.post("/api/auth/passkeys/register/options", map[string]any{}); r.status != http.StatusBadRequest {
		t.Fatalf("IP-address RP ID must 400, got %d %s", r.status, r.raw)
	}
}

func assertRecoveryAttemptsAreRateLimited(t *testing.T, b *backend) {
	t.Helper()
	// Repeated failed recovery attempts for an email must be rate-limited (429).
	targetEmail := "ratelimit-" + randomID() + "@example.org"
	var lastStatus int
	for i := 0; i < 12; i++ {
		r := b.browser(t).post("/api/auth/recover", map[string]string{
			"email": targetEmail, "recovery_code": "AAAA-BBBB-CCCC", "new_password": "new-password-123456",
		})
		lastStatus = r.status
		if lastStatus == http.StatusTooManyRequests {
			break
		}
	}
	if lastStatus != http.StatusTooManyRequests {
		t.Fatalf("expected 429 TOO_MANY_REQUESTS after repeated failed recovery attempts, got %d", lastStatus)
	}
}

// Story: only the bout owner (not a co-HNSO or another account) can delete a bout; deleting removes the bout, all of its
// child rows, and its exported StatsBook object while leaving saved teams and sponsors intact.
func TestOwnerCanDeleteBoutAndPurgeAllBoutData(t *testing.T) {
	objs := &fakeObjects{}
	b := newBackendWith(t, func(c *service.Config, _ *service.HandlerConfig) { c.Objects = objs })
	alice := b.newOwner(t)
	bob := b.newOwner(t)
	carol := b.newOwner(t)

	var up service.PresignedPost
	alice.into(alice.post("/api/sponsors/upload-url", map[string]any{"content_type": "image/png", "content_length": 1024}), &up)
	var sp service.SponsorView
	alice.into(alice.post("/api/sponsors", map[string]any{"name": "Local Rink", "tier": "banner", "asset_key": up.AssetKey}), &sp)

	bout := alice.newBout(t)
	if r := alice.do(http.MethodPut, "/api/bouts/"+bout.ID+"/sponsors", nil, map[string]any{"sponsor_ids": []string{sp.SponsorID}}); r.status != http.StatusOK {
		t.Fatalf("attach sponsor: %d %s", r.status, r.raw)
	}
	if r := alice.post("/api/bouts/"+bout.ID+"/co-hnsos", map[string]string{"email": bob.email}); r.status != http.StatusCreated {
		t.Fatalf("add co-hnso: %d %s", r.status, r.raw)
	}

	// Seed a ready statsbook export record so we verify object deletion.
	exportKey := "statsbooks/" + bout.ID + "/export.xlsx"
	must(t, b.repo.WithTx(context.Background(), func(ctx context.Context, tx store.Tx) error {
		return tx.UpsertStatsbookExport(ctx, store.StatsbookExport{BoutID: bout.ID, Status: store.ExportReady, S3Key: exportKey})
	}))

	// Co-HNSO and unrelated accounts must not delete Alice's bout.
	if r := bob.do(http.MethodDelete, "/api/bouts/"+bout.ID, nil, nil); r.status != http.StatusNotFound {
		t.Fatalf("co-hnso must not delete bout, got %d %s", r.status, r.raw)
	}
	if r := carol.do(http.MethodDelete, "/api/bouts/"+bout.ID, nil, nil); r.status != http.StatusNotFound {
		t.Fatalf("unrelated user must not delete bout, got %d %s", r.status, r.raw)
	}

	// Owner deletes the bout.
	if r := alice.do(http.MethodDelete, "/api/bouts/"+bout.ID, nil, nil); r.status != http.StatusOK {
		t.Fatalf("owner delete bout failed: %d %s", r.status, r.raw)
	}
	if r := alice.get("/api/bouts/" + bout.ID); r.status != http.StatusNotFound {
		t.Fatalf("deleted bout must 404, got %d", r.status)
	}
	if r := b.browser(t).get("/api/bouts/" + bout.ShortCode + "/public-snapshot"); r.status != http.StatusNotFound {
		t.Fatalf("deleted bout public snapshot must 404, got %d", r.status)
	}

	for _, table := range []string{
		"bouts", "bout_teams", "jams", "jam_teams", "bout_clocks", "bout_clock_snapshots",
		"bout_role_leases", "bout_role_locks", "scoring_trips", "fieldings", "penalties",
		"timeouts", "box_trips", "idempotency_keys", "bout_events", "bout_sponsors",
		"statsbook_exports", "bout_coach_plans", "bout_co_hnsos",
	} {
		if n := b.count(t, `SELECT COUNT(*) FROM `+table+` WHERE bout_id = $1`, bout.ID); n != 0 {
			t.Fatalf("expected 0 rows in %s for deleted bout, got %d", table, n)
		}
	}
	if !slices.Contains(objs.deleted, exportKey) {
		t.Fatalf("expected statsbook export %q to be deleted, deleted=%v", exportKey, objs.deleted)
	}
	// Saved teams and sponsors remain available to the owner.
	if n := b.count(t, `SELECT COUNT(*) FROM teams WHERE team_id IN ($1, $2)`, alice.home.ID, alice.away.ID); n != 2 {
		t.Fatalf("saved teams must survive bout deletion, got %d", n)
	}
	if n := b.count(t, `SELECT COUNT(*) FROM sponsors WHERE sponsor_id = $1`, sp.SponsorID); n != 1 {
		t.Fatalf("saved sponsors must survive bout deletion, got %d", n)
	}
}

// Story: an authenticated user exercises right-to-forget via DELETE /api/auth/me with email confirmation; their user row,
// credentials, passkeys, recovery codes, StatsBook template, keyboard shortcuts, teams, skaters, sponsors, owned bouts,
// co-HNSO links, and backing objects are all erased, the session cookie is cleared, and another user's data is untouched.
func TestDeleteAccountErasesProfileAndOwnedData(t *testing.T) {
	objs := &fakeObjects{}
	b := newBackendWith(t, func(c *service.Config, h *service.HandlerConfig) {
		c.Objects = objs
		h.ValidateStatsbookTemplate = func([]byte) error { return nil }
	})
	alice := b.newOwner(t)
	bob := b.newOwner(t)

	var me service.User
	alice.into(alice.get("/api/auth/me"), &me)

	// Populate every category of Alice's data: sponsor, statsbook template, recovery codes, passkey, bout, export, and co-HNSO on Bob's bout.
	var up service.PresignedPost
	alice.into(alice.post("/api/sponsors/upload-url", map[string]any{"content_type": "image/webp", "content_length": 2048}), &up)
	var sp service.SponsorView
	alice.into(alice.post("/api/sponsors", map[string]any{"name": "Derby Gear", "tier": "presenting", "asset_key": up.AssetKey}), &sp)

	if r := alice.do(http.MethodPut, "/api/auth/statsbook-template", nil, map[string]any{"workbook": []byte("fake-xlsx")}); r.status != http.StatusOK {
		t.Fatalf("upload template: %d %s", r.status, r.raw)
	}
	if r := alice.post("/api/auth/recovery-codes/regenerate", map[string]any{}); r.status != http.StatusOK {
		t.Fatalf("generate recovery codes: %d %s", r.status, r.raw)
	}
	if r := alice.do(http.MethodPut, "/api/auth/keybindings", nil, map[string]string{"sbo.toggle_jam": "F13"}); r.status != http.StatusOK {
		t.Fatalf("save keyboard shortcuts: %d %s", r.status, r.raw)
	}
	must(t, b.repo.WithTx(context.Background(), func(ctx context.Context, tx store.Tx) error {
		return tx.InsertPasskey(ctx, store.UserPasskey{
			CredentialID:   "dGVzdC1kZWwtMQ",
			UserID:         me.ID,
			Name:           "Phone Passkey",
			CredentialJSON: `{}`,
			CreatedAt:      time.Now().UTC(),
		})
	}))

	aliceBout := alice.newBout(t)
	exportKey := "statsbooks/" + aliceBout.ID + "/final.xlsx"
	must(t, b.repo.WithTx(context.Background(), func(ctx context.Context, tx store.Tx) error {
		return tx.UpsertStatsbookExport(ctx, store.StatsbookExport{BoutID: aliceBout.ID, Status: store.ExportReady, S3Key: exportKey})
	}))

	bobBout := bob.newBout(t)
	if r := bob.post("/api/bouts/"+bobBout.ID+"/co-hnsos", map[string]string{"email": alice.email}); r.status != http.StatusCreated {
		t.Fatalf("add alice as co-hnso on bob's bout: %d %s", r.status, r.raw)
	}

	// Missing/wrong email confirmation and cross-site CSRF must be rejected.
	if r := alice.do(http.MethodDelete, "/api/auth/me", nil, map[string]string{"confirm_email": "wrong@example.org"}); r.status != http.StatusBadRequest {
		t.Fatalf("wrong confirm_email must 400, got %d %s", r.status, r.raw)
	}
	csrfHeaders := map[string]string{"Sec-Fetch-Site": "cross-site", "Origin": "https://evil.example"}
	if r := alice.do(http.MethodDelete, "/api/auth/me", csrfHeaders, map[string]string{"confirm_email": alice.email}); r.status != http.StatusForbidden || r.code() != "CSRF_REJECTED" {
		t.Fatalf("cross-site account delete must 403 CSRF_REJECTED, got %d %s", r.status, r.raw)
	}

	// Confirm with matching email (case-insensitive).
	if r := alice.do(http.MethodDelete, "/api/auth/me", nil, map[string]string{"confirm_email": strings.ToUpper(alice.email)}); r.status != http.StatusOK {
		t.Fatalf("delete own account failed: %d %s", r.status, r.raw)
	}

	// Session cookie is cleared and credentials no longer work.
	if r := alice.get("/api/auth/me"); r.status != http.StatusUnauthorized {
		t.Fatalf("deleted user session must 401, got %d", r.status)
	}
	if r := b.browser(t).post("/api/auth/login", map[string]string{"email": alice.email, "password": "correct-horse-battery"}); r.status != http.StatusUnauthorized {
		t.Fatalf("login for deleted user must 401, got %d", r.status)
	}

	// Every table holding Alice's PII or owned resources is empty for her.
	assertDeletedUserTablesEmpty(t, b, me.ID, alice.home.ID, alice.away.ID)

	// Backing objects (export, sponsor asset, statsbook template) were deleted.
	templateKey := "templates/" + me.ID + "/statsbook.xlsx"
	assertObjectsDeleted(t, objs.deleted, exportKey, up.AssetKey, templateKey)

	// Bob's bout and account are completely unaffected.
	if r := bob.get("/api/bouts/" + bobBout.ID); r.status != http.StatusOK {
		t.Fatalf("bob's bout must remain intact, got %d %s", r.status, r.raw)
	}

	// The freed username can register a fresh account cleanly.
	if r := b.browser(t).post("/api/auth/register", map[string]string{"username": alice.email, "password": "brand-new-password-123"}); r.status != http.StatusOK {
		t.Fatalf("re-registering freed username must succeed, got %d %s", r.status, r.raw)
	}
}

func assertDeletedUserTablesEmpty(t *testing.T, b *backend, userID, homeTeamID, awayTeamID string) {
	t.Helper()
	checks := []struct {
		label string
		query string
		args  []any
	}{
		{"user row", `SELECT COUNT(*) FROM users WHERE user_id = $1`, []any{userID}},
		{"passkeys", `SELECT COUNT(*) FROM user_passkeys WHERE user_id = $1`, []any{userID}},
		{"recovery codes", `SELECT COUNT(*) FROM user_recovery_codes WHERE user_id = $1`, []any{userID}},
		{"statsbook template row", `SELECT COUNT(*) FROM user_statsbook_templates WHERE user_id = $1`, []any{userID}},
		{"keyboard shortcuts", `SELECT COUNT(*) FROM user_keybindings WHERE user_id = $1`, []any{userID}},
		{"teams", `SELECT COUNT(*) FROM teams WHERE owner_id = $1`, []any{userID}},
		{"skaters", `SELECT COUNT(*) FROM skaters WHERE team_id IN ($1, $2)`, []any{homeTeamID, awayTeamID}},
		{"sponsors", `SELECT COUNT(*) FROM sponsors WHERE owner_id = $1`, []any{userID}},
		{"owned bouts", `SELECT COUNT(*) FROM bouts WHERE owner_id = $1`, []any{userID}},
		{"co-hnso links", `SELECT COUNT(*) FROM bout_co_hnsos WHERE user_id = $1`, []any{userID}},
	}
	for _, c := range checks {
		if n := b.count(t, c.query, c.args...); n != 0 {
			t.Fatalf("%s not deleted: %d", c.label, n)
		}
	}
}

func assertObjectsDeleted(t *testing.T, deleted []string, wantKeys ...string) {
	t.Helper()
	for _, wantKey := range wantKeys {
		if !slices.Contains(deleted, wantKey) {
			t.Fatalf("expected object %q to be deleted, deleted=%v", wantKey, deleted)
		}
	}
}

// Story: new Head NSOs register with a plain non-PII username (no email required), legacy email-registered accounts keep
// signing in with their email as their username, and PUT /api/auth/username migrates an account to a new handle while
// updating Co-HNSO listings and rejecting duplicate usernames.
func TestUsernameAuthAndMigrationFromEmail(t *testing.T) {
	b := newBackend(t)
	handle := "rink-hnso-" + randomID()
	c := b.browser(t)
	if r := c.post("/api/auth/register", map[string]string{"username": handle, "password": ownerPassword}); r.status != http.StatusOK {
		t.Fatalf("username register failed: %d %s", r.status, r.raw)
	}
	var me service.User
	c.into(c.get("/api/auth/me"), &me)
	if me.Username != handle {
		t.Fatalf("expected username %q, got %+v", handle, me)
	}

	// Existing email-registered user signs in and is added as Co-HNSO on Bob's bout, then migrates to a non-PII handle.
	legacy := b.newOwner(t)
	bob := b.newOwner(t)
	bobBout := bob.newBout(t)
	if r := bob.post("/api/bouts/"+bobBout.ID+"/co-hnsos", map[string]string{"username": legacy.email}); r.status != http.StatusCreated {
		t.Fatalf("add legacy user as co-hnso: %d %s", r.status, r.raw)
	}

	// Duplicate username is rejected with 409 USERNAME_TAKEN.
	if r := legacy.do(http.MethodPut, "/api/auth/username", nil, map[string]string{"username": handle}); r.status != http.StatusConflict || r.code() != "USERNAME_TAKEN" {
		t.Fatalf("taken username must 409 USERNAME_TAKEN, got %d %s", r.status, r.raw)
	}
	// Invalid username (too short / spaces) is rejected with 400.
	if r := legacy.do(http.MethodPut, "/api/auth/username", nil, map[string]string{"username": "a b"}); r.status != http.StatusBadRequest {
		t.Fatalf("invalid username must 400, got %d %s", r.status, r.raw)
	}

	newHandle := "derby-handle-" + randomID()
	var renamed service.User
	legacy.into(legacy.do(http.MethodPut, "/api/auth/username", nil, map[string]string{"username": newHandle}), &renamed)
	if renamed.Username != newHandle {
		t.Fatalf("expected renamed username %q, got %+v", newHandle, renamed)
	}

	// Co-HNSO list on Bob's bout reflects the migrated handle, and login works with the new handle.
	var coList struct {
		CoHNSOs []service.CoHNSOView `json:"co_hnsos"`
	}
	bob.into(bob.get("/api/bouts/"+bobBout.ID+"/co-hnsos"), &coList)
	if len(coList.CoHNSOs) != 1 || coList.CoHNSOs[0].Username != newHandle {
		t.Fatalf("expected co-hnso list to reflect renamed username %q, got %+v", newHandle, coList.CoHNSOs)
	}
	if r := b.browser(t).post("/api/auth/login", map[string]string{"username": newHandle, "password": ownerPassword}); r.status != http.StatusOK {
		t.Fatalf("login with new username failed: %d %s", r.status, r.raw)
	}
}

// Story: an owner can delete unused teams (purging both teams and skaters), cannot delete a team while an existing bout
// references it (409 CONFLICT), cannot delete another user's team (404), and deleting a sponsor removes its backing object.
func TestDeleteTeamAndSponsorAssetCleanup(t *testing.T) {
	objs := &fakeObjects{}
	b := newBackendWith(t, func(c *service.Config, _ *service.HandlerConfig) { c.Objects = objs })
	alice := b.newOwner(t)
	bob := b.newOwner(t)

	bout := alice.newBout(t)

	// Another user cannot delete Alice's team.
	if r := bob.do(http.MethodDelete, "/api/teams/"+alice.home.ID, nil, nil); r.status != http.StatusNotFound {
		t.Fatalf("bob must not delete alice's team, got %d %s", r.status, r.raw)
	}
	// Team referenced by an existing bout is protected with 409 CONFLICT.
	if r := alice.do(http.MethodDelete, "/api/teams/"+alice.home.ID, nil, nil); r.status != http.StatusConflict {
		t.Fatalf("in-use team delete must 409, got %d %s", r.status, r.raw)
	}
	// Once the bout is deleted, the team and its skaters can be deleted cleanly.
	if r := alice.do(http.MethodDelete, "/api/bouts/"+bout.ID, nil, nil); r.status != http.StatusOK {
		t.Fatalf("delete bout: %d %s", r.status, r.raw)
	}
	if r := alice.do(http.MethodDelete, "/api/teams/"+alice.home.ID, nil, nil); r.status != http.StatusOK {
		t.Fatalf("delete unused team failed: %d %s", r.status, r.raw)
	}
	if n := b.count(t, `SELECT COUNT(*) FROM teams WHERE team_id = $1`, alice.home.ID); n != 0 {
		t.Fatalf("deleted team row still present: %d", n)
	}
	if n := b.count(t, `SELECT COUNT(*) FROM skaters WHERE team_id = $1`, alice.home.ID); n != 0 {
		t.Fatalf("deleted team's skaters still present: %d", n)
	}

	// Deleting a sponsor also deletes its backing S3 asset.
	var up service.PresignedPost
	alice.into(alice.post("/api/sponsors/upload-url", map[string]any{"content_type": "image/png", "content_length": 1024}), &up)
	var sp service.SponsorView
	alice.into(alice.post("/api/sponsors", map[string]any{"name": "Rink Coffee", "tier": "banner", "asset_key": up.AssetKey}), &sp)
	if r := alice.do(http.MethodDelete, "/api/sponsors/"+sp.SponsorID, nil, nil); r.status != http.StatusOK {
		t.Fatalf("delete sponsor: %d %s", r.status, r.raw)
	}
	if !slices.Contains(objs.deleted, up.AssetKey) {
		t.Fatalf("expected sponsor asset %q to be deleted, deleted=%v", up.AssetKey, objs.deleted)
	}
}

// Story: an owner edits a team (name, color, roster), edits a bout (metadata + attached sponsors), and edits a sponsor
// (metadata + replacing its image, which deletes the superseded asset), while other accounts are refused with 404.
func TestEditTeamsBoutsAndSponsors(t *testing.T) {
	objs := &fakeObjects{}
	b := newBackendWith(t, func(c *service.Config, _ *service.HandlerConfig) { c.Objects = objs })
	alice := b.newOwner(t)
	bob := b.newOwner(t)

	// Edit team name, color, and roster; bob cannot edit alice's team.
	if r := bob.do(http.MethodPut, "/api/teams/"+alice.home.ID, nil, map[string]any{"name": "Hijack", "color_hex": "#000000"}); r.status != http.StatusNotFound {
		t.Fatalf("bob must not edit alice's team, got %d %s", r.status, r.raw)
	}
	var updatedTeam service.TeamView
	alice.into(alice.do(http.MethodPut, "/api/teams/"+alice.home.ID, nil, map[string]any{
		"name":      "Renamed Rockets",
		"color_hex": "#123456",
		"skaters":   []map[string]string{{"number": "77", "name": "Lucky Seven"}},
	}), &updatedTeam)
	if updatedTeam.Name != "Renamed Rockets" || updatedTeam.ColorHex != "#123456" || len(updatedTeam.Skaters) != 1 || updatedTeam.Skaters[0].Number != "77" {
		t.Fatalf("unexpected updated team: %+v", updatedTeam)
	}

	// Create sponsor, edit it with a new image, and verify the replaced asset is deleted.
	var up1, up2 service.PresignedPost
	alice.into(alice.post("/api/sponsors/upload-url", map[string]any{"content_type": "image/png", "content_length": 1024}), &up1)
	alice.into(alice.post("/api/sponsors/upload-url", map[string]any{"content_type": "image/webp", "content_length": 1024}), &up2)
	var sp service.SponsorView
	alice.into(alice.post("/api/sponsors", map[string]any{"name": "Old Sponsor", "tier": "banner", "asset_key": up1.AssetKey}), &sp)

	var editedSp service.SponsorView
	alice.into(alice.post("/api/sponsors", map[string]any{
		"sponsor_id": sp.SponsorID,
		"name":       "New Sponsor",
		"tier":       "intermission",
		"asset_key":  up2.AssetKey,
		"click_url":  "https://example.org",
		"display_ms": 15000,
		"active":     false,
	}), &editedSp)
	if editedSp.Name != "New Sponsor" || editedSp.Tier != "intermission" || editedSp.DisplayMs != 15000 || editedSp.Active || editedSp.AssetKey != up2.AssetKey {
		t.Fatalf("unexpected edited sponsor: %+v", editedSp)
	}
	if !slices.Contains(objs.deleted, up1.AssetKey) {
		t.Fatalf("expected replaced sponsor asset %q to be deleted, deleted=%v", up1.AssetKey, objs.deleted)
	}

	// Edit bout metadata and attached sponsors; bob cannot edit alice's bout.
	bout := alice.newBout(t)
	if r := bob.do(http.MethodPut, "/api/bouts/"+bout.ID, nil, map[string]any{"title": "Nope"}); r.status != http.StatusNotFound {
		t.Fatalf("bob must not edit alice's bout, got %d %s", r.status, r.raw)
	}
	var editedBout service.BoutView
	alice.into(alice.do(http.MethodPut, "/api/bouts/"+bout.ID, nil, map[string]any{
		"title":            "Championship Final",
		"venue":            "Civic Arena",
		"event_date":       "2026-12-20",
		"sanctioning_body": "WFTDA",
		"sponsor_ids":      []string{sp.SponsorID},
	}), &editedBout)
	if editedBout.Title != "Championship Final" || editedBout.Venue != "Civic Arena" || editedBout.EventDate != "2026-12-20" ||
		editedBout.SanctioningBody != "WFTDA" || !slices.Equal(editedBout.SponsorIDs, []string{sp.SponsorID}) {
		t.Fatalf("unexpected edited bout: %+v", editedBout)
	}
}
