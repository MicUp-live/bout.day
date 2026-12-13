package contracts

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	_ "modernc.org/sqlite"

	"jamline/internal/engine"
	"jamline/internal/localserver"
	"jamline/internal/service"
	"jamline/internal/store"
	"jamline/internal/store/sqlite"
)

func TestLocalSQLiteBoutLifecycleAndPersistence(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "jamline.db")

	repo, err := sqlite.Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	t0 := time.Date(2026, 6, 1, 18, 0, 0, 0, time.UTC)
	svc, err := service.New(service.Config{
		Repo:        repo,
		Broadcaster: &recordingBroadcaster{},
		TokenKey:    []byte("0123456789abcdef0123456789abcdef"),
		Now:         func() time.Time { return t0 },
	})
	if err != nil {
		t.Fatalf("service.New: %v", err)
	}

	user, err := svc.Register(ctx, "hnso@local.test", "super-secret-pass")
	if err != nil {
		t.Fatalf("Register: %v", err)
	}
	if _, err := svc.Login(ctx, "hnso@local.test", "super-secret-pass"); err != nil {
		t.Fatalf("Login: %v", err)
	}
	sess := service.Session{UserID: user.ID}

	home, err := svc.CreateTeam(ctx, sess, service.TeamInput{
		Name: "Local Home", ColorHex: "#2563EB",
		Skaters: []service.SkaterInput{{Number: "10", Name: "Alpha"}, {Number: "20", Name: "Beta"}},
	})
	if err != nil {
		t.Fatalf("CreateTeam home: %v", err)
	}
	away, err := svc.CreateTeam(ctx, sess, service.TeamInput{
		Name: "Local Away", ColorHex: "#DC2626",
		Skaters: []service.SkaterInput{{Number: "30", Name: "Gamma"}},
	})
	if err != nil {
		t.Fatalf("CreateTeam away: %v", err)
	}

	bout, err := svc.CreateBout(ctx, sess, service.BoutInput{
		HomeTeamID: home.ID, AwayTeamID: away.ID,
		Title: "Offline Scrimmage", Venue: "Community Rink", EventDate: "2026-06-01",
	})
	if err != nil {
		t.Fatalf("CreateBout: %v", err)
	}

	req, err := svc.RequestRole(ctx, bout.ID, service.RoleRequest{
		JoinPIN: bout.JoinPIN, Role: service.RoleSBO, DeviceID: "dev-sbo-1", OfficialName: "Sam SBO",
	})
	if err != nil {
		t.Fatalf("RequestRole: %v", err)
	}
	if _, err := svc.ApproveRole(ctx, sess, bout.ID, req.RequestID); err != nil {
		t.Fatalf("ApproveRole: %v", err)
	}
	claim, err := svc.PollRoleRequest(ctx, bout.ID, req.RequestID, req.ClaimSecret)
	if err != nil {
		t.Fatalf("PollRoleRequest: %v", err)
	}
	if claim.Status != "locked" || claim.Token == "" {
		t.Fatalf("unexpected claim: %+v", claim)
	}

	cmdRes, err := svc.ApplyCommand(ctx, claim.Token, bout.ID, "cmd-start-jam-1", service.Command{
		Type:       "start_jam",
		ClientAtMs: t0.UnixMilli(),
	})
	if err != nil {
		t.Fatalf("start_jam: %v", err)
	}
	if !cmdRes.State.JamClock.Running || cmdRes.State.Period != 1 || cmdRes.State.Jam != 1 {
		t.Fatalf("unexpected state after start_jam: %+v", cmdRes.State)
	}

	if err := repo.Close(); err != nil {
		t.Fatalf("repo.Close: %v", err)
	}

	// Reopen from disk to confirm full persistence across offline restarts.
	reopened, err := sqlite.Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("sqlite.Open reopen: %v", err)
	}
	defer func() { _ = reopened.Close() }()

	svc2, err := service.New(service.Config{
		Repo:        reopened,
		Broadcaster: &recordingBroadcaster{},
		TokenKey:    []byte("0123456789abcdef0123456789abcdef"),
		Now:         func() time.Time { return t0.Add(5 * time.Second) },
	})
	if err != nil {
		t.Fatalf("service.New reopen: %v", err)
	}
	snap, err := svc2.PublicSnapshot(ctx, bout.ShortCode)
	if err != nil {
		t.Fatalf("PublicSnapshot after reopen: %v", err)
	}
	if !snap.State.JamClock.Running || snap.State.Period != 1 || snap.State.Jam != 1 {
		t.Fatalf("persisted state mismatch: %+v", snap.State)
	}

	err = reopened.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		return tx.InsertBout(ctx, store.Bout{
			ID: "b_dup_test", ShortCode: bout.ShortCode, JoinPIN: "123456", OwnerID: user.ID,
			HomeTeamID: home.ID, AwayTeamID: away.ID, RulesetID: "standard-flat-track", RulesetJSON: "{}", Status: store.BoutScheduled,
		})
	})
	if !errors.Is(err, store.ErrDuplicateShortCode) {
		t.Fatalf("duplicate short_code must return ErrDuplicateShortCode, got %v", err)
	}
}

func TestLocalSQLiteUpgradeDropsLegacyProjectionTables(t *testing.T) {
	for _, version := range []int{0, 5} {
		t.Run(fmt.Sprintf("upgrade version %d", version), func(t *testing.T) {
			assertLocalSQLiteProjectionUpgrade(t, version)
		})
	}
}

func assertLocalSQLiteProjectionUpgrade(t *testing.T, version int) {
	t.Helper()
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "jamline.db")
	const boutID = "active-bout"
	game := newGame(t, engine.StandardFlatTrackRules())
	must(t, game.StartJam(1000))
	engineJSON, err := game.MarshalSnapshot()
	must(t, err)
	want := store.ClockSnapshot{Seq: 2, ClocksJSON: "[]", JamStateJSON: "{}", EngineJSON: string(engineJSON), AtMs: 1000}

	repo, err := sqlite.Open(ctx, dbPath)
	must(t, err)
	must(t, repo.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		return tx.InsertClockSnapshot(ctx, boutID, want)
	}))
	must(t, repo.Close())

	legacyTables := []string{"jams", "jam_teams", "bout_clocks", "scoring_trips", "fieldings", "penalties", "timeouts", "box_trips"}
	rawDB, err := sql.Open("sqlite", dbPath)
	must(t, err)
	for _, table := range legacyTables {
		_, err := rawDB.ExecContext(ctx, `CREATE TABLE `+table+` (bout_id TEXT NOT NULL)`)
		must(t, err)
		_, err = rawDB.ExecContext(ctx, `INSERT INTO `+table+` (bout_id) VALUES (?)`, boutID)
		must(t, err)
	}
	_, err = rawDB.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d;", version))
	must(t, err)
	must(t, rawDB.Close())

	upgraded, err := sqlite.Open(ctx, dbPath)
	must(t, err)
	defer upgraded.Close()
	var got store.ClockSnapshot
	must(t, upgraded.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		var err error
		got, err = tx.LatestClockSnapshot(ctx, boutID)
		return err
	}))
	if got != want {
		t.Fatalf("upgrade must preserve the active bout snapshot, got sequence %d at %d", got.Seq, got.AtMs)
	}

	inspector, err := sql.Open("sqlite", dbPath)
	must(t, err)
	defer inspector.Close()
	var migratedVersion int
	must(t, inspector.QueryRowContext(ctx, "PRAGMA user_version").Scan(&migratedVersion))
	if migratedVersion != 6 {
		t.Fatalf("upgraded version = %d, want 6", migratedVersion)
	}
	for _, table := range legacyTables {
		var remaining int
		must(t, inspector.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_schema WHERE type = 'table' AND name = ?`, table).Scan(&remaining))
		if remaining != 0 {
			t.Errorf("upgrade retained legacy table %s", table)
		}
	}
}

func TestLocalSQLiteRejectsFutureSchemaVersion(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "jamline.db")
	rawDB, err := sql.Open("sqlite", dbPath)
	must(t, err)
	_, err = rawDB.ExecContext(ctx, "PRAGMA user_version = 7")
	must(t, err)
	must(t, rawDB.Close())

	repo, err := sqlite.Open(ctx, dbPath)
	if repo != nil {
		defer repo.Close()
	}
	if err == nil || !strings.Contains(err.Error(), "schema version 7 is newer than supported version 6") {
		t.Fatalf("SQLite must refuse a newer schema, got %v", err)
	}
}

func TestLocalServerOfflineStartupAndSSE(t *testing.T) {
	ctx := context.Background()
	fakeWeb := fstest.MapFS{
		"index.html":           {Data: []byte("<!doctype html><html><body>JamLine Offline</body></html>")},
		"docs/help/index.html": {Data: []byte("<!doctype html><html><body>JamLine Help</body></html>")},
		"app.js":               {Data: []byte("console.log('ok');")},
	}

	srv, err := localserver.New(ctx, localserver.Config{
		DataDir: t.TempDir(),
		WebFS:   fakeWeb,
	})
	if err != nil {
		t.Fatalf("localserver.New: %v", err)
	}
	defer func() { _ = srv.Close() }()

	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	assertLocalSPAAndDocsRoutes(t, ts.URL)
	assertLocalTimeEndpoint(t, ts.URL)

	u, sessCookie, authedClient := registerLocalOwner(t, ts.URL)
	assertLocalObjectSecurity(t, ts.URL, authedClient, u.ID)

	sess := service.Session{UserID: u.ID}
	bout := createLocalTestBout(t, ctx, srv, sess)
	assertLocalSSEStream(t, ctx, srv, ts.URL, sess, bout, sessCookie)
}

func assertLocalSPAAndDocsRoutes(t *testing.T, baseURL string) {
	t.Helper()
	for _, tc := range []struct {
		path, wantSubstr string
	}{
		{"/", "JamLine Offline"},
		{"/b/TEST01", "JamLine Offline"},
		{"/docs/help/", "JamLine Help"},
	} {
		res, err := http.Get(baseURL + tc.path)
		if err != nil {
			t.Fatalf("GET %s: %v", tc.path, err)
		}
		body, _ := io.ReadAll(res.Body)
		_ = res.Body.Close()
		if res.StatusCode != http.StatusOK || !strings.Contains(string(body), tc.wantSubstr) {
			t.Fatalf("GET %s: status=%d body=%q, want %q", tc.path, res.StatusCode, string(body), tc.wantSubstr)
		}
	}

	noRedirect := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	for _, p := range []string{"/docs/walkthrough", "/docs/walkthrough/"} {
		res, err := noRedirect.Get(baseURL + p)
		if err != nil {
			t.Fatalf("GET %s: %v", p, err)
		}
		_ = res.Body.Close()
		if res.StatusCode != http.StatusMovedPermanently || res.Header.Get("Location") != "/docs/help/" {
			t.Fatalf("GET %s: status=%d location=%q, want 301 -> /docs/help/", p, res.StatusCode, res.Header.Get("Location"))
		}
	}
}

func assertLocalTimeEndpoint(t *testing.T, baseURL string) {
	t.Helper()
	timeRes, err := http.Get(baseURL + "/api/time")
	if err != nil {
		t.Fatalf("GET /api/time: %v", err)
	}
	var timeBody map[string]int64
	if err := json.NewDecoder(timeRes.Body).Decode(&timeBody); err != nil {
		t.Fatalf("decode /api/time: %v", err)
	}
	_ = timeRes.Body.Close()
	if timeBody["server_now_ms"] <= 0 {
		t.Fatalf("unexpected /api/time body: %+v", timeBody)
	}
}

func registerLocalOwner(t *testing.T, baseURL string) (service.User, *http.Cookie, *http.Client) {
	t.Helper()
	jar, err := cookiejar.New(nil)
	must(t, err)
	client := &http.Client{Jar: jar}

	regReq, err := http.NewRequest(http.MethodPost, baseURL+"/api/auth/register",
		bytes.NewBufferString(`{"email":"lan@local.test","password":"offline-password-123"}`))
	if err != nil {
		t.Fatalf("new register request: %v", err)
	}
	regReq.Header.Set("Content-Type", "application/json")
	regReq.Header.Set("Origin", baseURL)
	regRes, err := client.Do(regReq)
	if err != nil {
		t.Fatalf("POST /api/auth/register: %v", err)
	}
	var u service.User
	must(t, json.NewDecoder(regRes.Body).Decode(&u))
	_ = regRes.Body.Close()
	if regRes.StatusCode != http.StatusOK {
		t.Fatalf("register status %d, want 200", regRes.StatusCode)
	}
	var sessCookie *http.Cookie
	for _, c := range regRes.Cookies() {
		if c.Name == service.SessionCookie {
			sessCookie = c
		}
	}
	if sessCookie == nil {
		t.Fatalf("missing %s cookie", service.SessionCookie)
	}
	if sessCookie.Secure {
		t.Fatalf("expected plain-HTTP local cookie to omit Secure flag")
	}
	return u, sessCookie, client
}

func postMultipartObject(t *testing.T, client *http.Client, baseURL, key string, content []byte) int {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	must(t, mw.WriteField("key", key))
	fw, err := mw.CreateFormFile("file", "upload.bin")
	must(t, err)
	_, err = fw.Write(content)
	must(t, err)
	must(t, mw.Close())

	req, err := http.NewRequest(http.MethodPost, baseURL+"/_local/objects", &buf)
	must(t, err)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	res, err := client.Do(req)
	must(t, err)
	_ = res.Body.Close()
	return res.StatusCode
}

func assertLocalObjectSecurity(t *testing.T, baseURL string, authed *http.Client, userID string) {
	t.Helper()
	anon := &http.Client{}
	validKey := "sponsors/" + userID + "/0123456789abcdef.png"
	if code := postMultipartObject(t, anon, baseURL, validKey, []byte("png")); code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated upload must be 401, got %d", code)
	}
	for _, bad := range []struct {
		key  string
		want int
	}{
		{`sponsors\..\..\evil.txt`, http.StatusBadRequest},
		{"sponsors/../evil.png", http.StatusBadRequest},
		{"sponsors/" + userID + "/xss.svg", http.StatusBadRequest},
		{"sponsors/" + userID + "/xss.html", http.StatusBadRequest},
		{"sponsors/u_other/0123456789abcdef.png", http.StatusForbidden},
		{"statsbooks/b_1/STATS-2026-06-01_A_vs_B.xlsx", http.StatusForbidden},
	} {
		if code := postMultipartObject(t, authed, baseURL, bad.key, []byte("bad")); code != bad.want {
			t.Fatalf("upload %q: got %d, want %d", bad.key, code, bad.want)
		}
	}
	if code := postMultipartObject(t, authed, baseURL, validKey, []byte("png-data")); code != http.StatusNoContent {
		t.Fatalf("valid sponsor upload: got %d, want 204", code)
	}
	res, err := http.Get(baseURL + "/" + validKey)
	must(t, err)
	_ = res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("GET uploaded sponsor %q: got %d, want 200", validKey, res.StatusCode)
	}
	for _, dirPath := range []string{"/sponsors/", "/sponsors/" + userID + "/"} {
		dres, err := http.Get(baseURL + dirPath)
		must(t, err)
		_ = dres.Body.Close()
		if dres.StatusCode != http.StatusNotFound {
			t.Fatalf("directory listing %s must return 404, got %d", dirPath, dres.StatusCode)
		}
	}
	unauthedStats, err := http.Get(baseURL + "/_local/statsbooks/")
	must(t, err)
	_ = unauthedStats.Body.Close()
	if unauthedStats.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated /_local/statsbooks/ must return 401, got %d", unauthedStats.StatusCode)
	}
	authedStats, err := authed.Get(baseURL + "/_local/statsbooks/")
	must(t, err)
	_ = authedStats.Body.Close()
	if authedStats.StatusCode != http.StatusNotFound {
		t.Fatalf("authenticated directory listing /_local/statsbooks/ must return 404, got %d", authedStats.StatusCode)
	}
}

func createLocalTestBout(t *testing.T, ctx context.Context, srv *localserver.Server, sess service.Session) service.BoutView {
	t.Helper()
	home, err := srv.Service.CreateTeam(ctx, sess, service.TeamInput{Name: "Home", ColorHex: "#111111"})
	if err != nil {
		t.Fatalf("CreateTeam home: %v", err)
	}
	away, err := srv.Service.CreateTeam(ctx, sess, service.TeamInput{Name: "Away", ColorHex: "#222222"})
	if err != nil {
		t.Fatalf("CreateTeam away: %v", err)
	}
	bout, err := srv.Service.CreateBout(ctx, sess, service.BoutInput{HomeTeamID: home.ID, AwayTeamID: away.ID, Title: "SSE Bout"})
	if err != nil {
		t.Fatalf("CreateBout: %v", err)
	}
	return bout
}

func assertLocalSSEStream(t *testing.T, ctx context.Context, srv *localserver.Server, baseURL string, sess service.Session, bout service.BoutView, _ *http.Cookie) {
	t.Helper()
	snap, err := srv.Service.PublicSnapshot(ctx, bout.ShortCode)
	if err != nil {
		t.Fatalf("PublicSnapshot: %v", err)
	}
	if snap.Realtime == nil || snap.Realtime.SSEURL != "/_local/events" {
		t.Fatalf("expected local SSE realtime info, got %+v", snap.Realtime)
	}
	badSSE, err := http.Get(baseURL + snap.Realtime.SSEURL + "?channel=/public/")
	must(t, err)
	_ = badSSE.Body.Close()
	if badSSE.StatusCode != http.StatusBadRequest {
		t.Fatalf("empty SSE bout channel must return 400, got %d", badSSE.StatusCode)
	}

	reader, closeSSE := openLocalSSE(t, ctx, baseURL+snap.Realtime.SSEURL+"?channel="+service.PublicChannel(bout.ID))
	defer closeSSE()
	startJamAsSBO(t, ctx, srv, sess, bout)
	delta := readLocalSSEDelta(t, reader)
	if delta["type"] != "start_jam" {
		t.Fatalf("unexpected SSE delta type: %+v", delta)
	}

	assertLocalTeamAndBoutLifecycle(t, ctx, srv, sess, bout)
	assertLocalAccountDeletion(t, ctx, srv, sess)
}

// openLocalSSE connects and waits for the ": connected" comment so the subscription is registered before anything publishes.
func openLocalSSE(t *testing.T, ctx context.Context, url string) (*bufio.Reader, func()) {
	t.Helper()
	sseCtx, cancelSSE := context.WithTimeout(ctx, 5*time.Second)
	sseReq, err := http.NewRequestWithContext(sseCtx, http.MethodGet, url, nil)
	if err != nil {
		cancelSSE()
		t.Fatalf("new SSE request: %v", err)
	}
	sseRes, err := http.DefaultClient.Do(sseReq)
	if err != nil {
		cancelSSE()
		t.Fatalf("connect SSE: %v", err)
	}
	closeSSE := func() {
		_ = sseRes.Body.Close()
		cancelSSE()
	}
	if sseRes.StatusCode != http.StatusOK {
		closeSSE()
		t.Fatalf("SSE status %d, want 200", sseRes.StatusCode)
	}
	reader := bufio.NewReader(sseRes.Body)
	line, err := reader.ReadString('\n')
	if err != nil || !strings.HasPrefix(line, ": connected") {
		closeSSE()
		t.Fatalf("expected SSE connected comment, got %q (err=%v)", line, err)
	}
	return reader, closeSSE
}

func startJamAsSBO(t *testing.T, ctx context.Context, srv *localserver.Server, sess service.Session, bout service.BoutView) {
	t.Helper()
	reqRole, err := srv.Service.RequestRole(ctx, bout.ID, service.RoleRequest{
		JoinPIN: bout.JoinPIN, Role: service.RoleSBO, DeviceID: "dev-1", OfficialName: "SBO",
	})
	if err != nil {
		t.Fatalf("RequestRole: %v", err)
	}
	if _, err := srv.Service.ApproveRole(ctx, sess, bout.ID, reqRole.RequestID); err != nil {
		t.Fatalf("ApproveRole: %v", err)
	}
	claim, err := srv.Service.PollRoleRequest(ctx, bout.ID, reqRole.RequestID, reqRole.ClaimSecret)
	if err != nil {
		t.Fatalf("PollRoleRequest: %v", err)
	}
	if _, err := srv.Service.ApplyCommand(ctx, claim.Token, bout.ID, "sse-jam-1", service.Command{
		Type:       "start_jam",
		ClientAtMs: time.Now().UnixMilli(),
	}); err != nil {
		t.Fatalf("ApplyCommand: %v", err)
	}
}

func readLocalSSEDelta(t *testing.T, reader *bufio.Reader) map[string]any {
	t.Helper()
	var dataLine string
	for range 5 {
		l, err := reader.ReadString('\n')
		if err != nil {
			t.Fatalf("read SSE frame: %v", err)
		}
		if strings.HasPrefix(l, "data: ") {
			dataLine = strings.TrimPrefix(strings.TrimSpace(l), "data: ")
			break
		}
	}
	if dataLine == "" {
		t.Fatalf("did not receive SSE data frame after start_jam")
	}
	var delta map[string]any
	if err := json.Unmarshal([]byte(dataLine), &delta); err != nil {
		t.Fatalf("unmarshal SSE delta: %v", err)
	}
	return delta
}

func assertLocalTeamAndBoutLifecycle(t *testing.T, ctx context.Context, srv *localserver.Server, sess service.Session, bout service.BoutView) {
	t.Helper()
	if _, err := srv.Service.UpdateTeam(ctx, sess, bout.HomeTeamID, service.TeamInput{Name: "Updated Home", ColorHex: "#223344"}); err != nil {
		t.Fatalf("local UpdateTeam: %v", err)
	}
	if _, err := srv.Service.UpdateBout(ctx, sess, bout.ID, service.BoutUpdateInput{Title: "Updated SSE Bout", Venue: "Local Rink"}); err != nil {
		t.Fatalf("local UpdateBout: %v", err)
	}
	if err := srv.Service.DeleteTeam(ctx, sess, bout.HomeTeamID); !errors.Is(err, service.ErrTeamInUse) {
		t.Fatalf("local in-use DeleteTeam must return ErrTeamInUse, got %v", err)
	}
	if err := srv.Service.DeleteBout(ctx, sess, bout.ID); err != nil {
		t.Fatalf("local DeleteBout: %v", err)
	}
	if _, err := srv.Service.Bout(ctx, sess, bout.ID); !errors.Is(err, service.ErrNotFound) {
		t.Fatalf("deleted local bout must return ErrNotFound, got %v", err)
	}
	if err := srv.Service.DeleteTeam(ctx, sess, bout.HomeTeamID); err != nil {
		t.Fatalf("local DeleteTeam after bout delete: %v", err)
	}
}

func assertLocalAccountDeletion(t *testing.T, ctx context.Context, srv *localserver.Server, sess service.Session) {
	t.Helper()
	me, err := srv.Service.Me(ctx, sess)
	if err != nil {
		t.Fatalf("local Me: %v", err)
	}
	if err := srv.Service.DeleteAccount(ctx, sess, me.Username); err != nil {
		t.Fatalf("local DeleteAccount: %v", err)
	}
	if _, err := srv.Service.Me(ctx, sess); !errors.Is(err, service.ErrNoSession) {
		t.Fatalf("deleted local user must return ErrNoSession, got %v", err)
	}
}
