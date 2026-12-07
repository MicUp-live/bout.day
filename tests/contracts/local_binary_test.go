package contracts

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"jamline/internal/localserver"
	"jamline/internal/service"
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
}

func TestLocalServerOfflineStartupAndSSE(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	fakeWeb := fstest.MapFS{
		"index.html": {Data: []byte("<!doctype html><html><body>JamLine Offline</body></html>")},
		"app.js":     {Data: []byte("console.log('ok');")},
	}

	srv, err := localserver.New(ctx, localserver.Config{
		DataDir: dataDir,
		WebFS:   fakeWeb,
	})
	if err != nil {
		t.Fatalf("localserver.New: %v", err)
	}
	defer func() { _ = srv.Close() }()

	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// 1. SPA root and extensionless deep link both serve index.html.
	for _, p := range []string{"/", "/b/TEST01"} {
		res, err := http.Get(ts.URL + p)
		if err != nil {
			t.Fatalf("GET %s: %v", p, err)
		}
		_ = res.Body.Close()
		if res.StatusCode != http.StatusOK {
			t.Fatalf("GET %s: status %d, want 200", p, res.StatusCode)
		}
	}

	// 2. /api/time responds with server_now_ms.
	timeRes, err := http.Get(ts.URL + "/api/time")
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

	// 3. Register over plain HTTP returns a session cookie without Secure so LAN clients work.
	regReq, err := http.NewRequest(http.MethodPost, ts.URL+"/api/auth/register",
		bytes.NewBufferString(`{"email":"lan@local.test","password":"offline-password-123"}`))
	if err != nil {
		t.Fatalf("new register request: %v", err)
	}
	regReq.Header.Set("Content-Type", "application/json")
	regReq.Header.Set("Origin", ts.URL)
	regRes, err := http.DefaultClient.Do(regReq)
	if err != nil {
		t.Fatalf("POST /api/auth/register: %v", err)
	}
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

	// 4. Create a bout and verify public-snapshot advertises local SSE + streams live command deltas.
	u, err := srv.Service.Login(ctx, "lan@local.test", "offline-password-123")
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	sess := service.Session{UserID: u.ID}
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

	snap, err := srv.Service.PublicSnapshot(ctx, bout.ShortCode)
	if err != nil {
		t.Fatalf("PublicSnapshot: %v", err)
	}
	if snap.Realtime == nil || snap.Realtime.SSEURL != "/_local/events" {
		t.Fatalf("expected local SSE realtime info, got %+v", snap.Realtime)
	}

	sseCtx, cancelSSE := context.WithTimeout(ctx, 5*time.Second)
	defer cancelSSE()
	sseReq, err := http.NewRequestWithContext(sseCtx, http.MethodGet,
		ts.URL+snap.Realtime.SSEURL+"?channel="+service.PublicChannel(bout.ID), nil)
	if err != nil {
		t.Fatalf("new SSE request: %v", err)
	}
	sseRes, err := http.DefaultClient.Do(sseReq)
	if err != nil {
		t.Fatalf("connect SSE: %v", err)
	}
	defer func() { _ = sseRes.Body.Close() }()
	if sseRes.StatusCode != http.StatusOK {
		t.Fatalf("SSE status %d, want 200", sseRes.StatusCode)
	}

	reader := bufio.NewReader(sseRes.Body)
	// Read initial ": connected" comment so we know the subscription is registered before publishing.
	line, err := reader.ReadString('\n')
	if err != nil || !strings.HasPrefix(line, ": connected") {
		t.Fatalf("expected SSE connected comment, got %q (err=%v)", line, err)
	}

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
	if delta["type"] != "start_jam" {
		t.Fatalf("unexpected SSE delta type: %+v", delta)
	}
}
