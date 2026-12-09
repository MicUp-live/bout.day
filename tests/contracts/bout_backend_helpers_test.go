package contracts

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"jamline/internal/service"
	"jamline/internal/store/dsql"
)

type publication struct {
	channel string
	delta   any
}

type recordingBroadcaster struct {
	mu   sync.Mutex
	sent []publication
}

func (r *recordingBroadcaster) Publish(_ context.Context, channel string, delta any) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.sent = append(r.sent, publication{channel, delta})
	return nil
}

func (r *recordingBroadcaster) on(channel string) []any {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []any
	for _, p := range r.sent {
		if p.channel == channel {
			out = append(out, p.delta)
		}
	}
	return out
}

var yes, no = ptr(true), ptr(false)

func ptr[T any](v T) *T { return &v }

type backend struct {
	pool *pgxpool.Pool
	repo *dsql.Repository
	pub  *recordingBroadcaster
	svc  *service.Service
	api  *httptest.Server
}

func newBackend(t *testing.T) *backend {
	t.Helper()
	return newBackendWith(t, nil)
}

// newBackendWith lets a story pin the server clock or plug in object and queue fakes; handler settings come from the same hook.
func newBackendWith(t *testing.T, configure func(*service.Config, *service.HandlerConfig)) *backend {
	t.Helper()
	pool := backendPool(t)
	b := &backend{pool: pool, repo: dsql.New(pool), pub: &recordingBroadcaster{}}
	cfg := service.Config{Repo: b.repo, Broadcaster: b.pub, TokenKey: []byte(randomID() + randomID() + randomID())}
	var hcfg service.HandlerConfig
	if configure != nil {
		configure(&cfg, &hcfg)
	}
	svc, err := service.New(cfg)
	must(t, err)
	b.svc = svc
	handler := service.NewHandler(svc, hcfg)
	// The cookie jar withholds Secure cookies from plain HTTP.
	if hcfg.InsecureCookies {
		b.api = httptest.NewServer(handler)
	} else {
		b.api = httptest.NewTLSServer(handler)
	}
	t.Cleanup(b.api.Close)
	return b
}

type testClock struct {
	mu  sync.Mutex
	now time.Time
}

func newTestClock() *testClock { return &testClock{now: time.Now()} }

func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *testClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

func randomID() string {
	buf := make([]byte, 8)
	_, _ = rand.Read(buf)
	return hex.EncodeToString(buf)
}

// client is one browser: its own cookie jar, and same-origin headers like a page served from the API origin.
type client struct {
	b    *backend
	http *http.Client
	t    *testing.T
}

func (b *backend) browser(t *testing.T) *client {
	jar, err := cookiejar.New(nil)
	must(t, err)
	return &client{b: b, http: &http.Client{Jar: jar, Transport: b.api.Client().Transport, Timeout: 20 * time.Second}, t: t}
}

type response struct {
	status int
	header http.Header
	body   map[string]any
	raw    []byte
}

func (r response) code() string {
	s, _ := r.body["error"].(string)
	return s
}

func (c *client) do(method, path string, headers map[string]string, body any) response {
	c.t.Helper()
	var rd io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		must(c.t, err)
		rd = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, c.b.api.URL+path, rd)
	must(c.t, err)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	for k, v := range headers {
		if v == "" {
			req.Header.Del(k)
		} else {
			req.Header.Set(k, v)
		}
	}
	resp, err := c.http.Do(req)
	must(c.t, err)
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	must(c.t, err)
	out := response{status: resp.StatusCode, header: resp.Header, raw: raw}
	_ = json.Unmarshal(raw, &out.body)
	return out
}

func (c *client) post(path string, body any) response { return c.do(http.MethodPost, path, nil, body) }
func (c *client) get(path string) response            { return c.do(http.MethodGet, path, nil, nil) }

func (c *client) into(r response, v any) {
	c.t.Helper()
	if r.status >= 300 {
		c.t.Fatalf("unexpected %d: %s", r.status, r.raw)
	}
	must(c.t, json.Unmarshal(r.raw, v))
}

const ownerPassword = "correct horse battery staple"

// owner is a signed-in Head NSO with two saved teams.
type owner struct {
	*client
	email      string
	home, away service.TeamView
}

func (b *backend) newOwner(t *testing.T) *owner {
	t.Helper()
	o := &owner{client: b.browser(t), email: "hnso-" + randomID() + "@example.org"}
	if r := o.post("/api/auth/register", map[string]string{"email": o.email, "password": ownerPassword}); r.status != http.StatusOK {
		t.Fatalf("register: %d %s", r.status, r.raw)
	}
	o.into(o.post("/api/teams", service.TeamInput{Name: "Home Rollers", ColorHex: "#AA0000", Skaters: []service.SkaterInput{
		{Number: "12", Name: "Ada"}, {Number: "7", Name: "Bea"}, {Number: "21", Name: "Cam"}, {Number: "33", Name: "Dot"}, {Number: "44", Name: "Eve"},
	}}), &o.home)
	o.into(o.post("/api/teams", service.TeamInput{Name: "Away Jammers", ColorHex: "#0000AA", Skaters: []service.SkaterInput{
		{Number: "9", Name: "Fay"}, {Number: "3", Name: "Gus"}, {Number: "17", Name: "Hal"}, {Number: "55", Name: "Ivy"}, {Number: "66", Name: "Jo"},
	}}), &o.away)
	return o
}

func (o *owner) newBout(t *testing.T) service.BoutView {
	t.Helper()
	var bout service.BoutView
	o.into(o.post("/api/bouts", service.BoutInput{HomeTeamID: o.home.ID, AwayTeamID: o.away.ID, Title: "Contract Bout", SanctioningBody: "Test Body"}), &bout)
	return bout
}

func (o *owner) skater(team service.TeamView, number string) string {
	for _, s := range team.Skaters {
		if s.Number == number {
			return s.ID
		}
	}
	o.t.Fatalf("no skater %s on %s", number, team.Name)
	return ""
}

// claim runs the one-QR flow end to end: request with the join PIN, Head NSO approval, then the device's claim poll.
func (o *owner) claim(t *testing.T, bout service.BoutView, role, deviceID, name string) string {
	t.Helper()
	dev := o.b.browser(t)
	var created service.RoleRequestCreated
	dev.into(dev.post("/api/bouts/"+bout.ID+"/role-requests", service.RoleRequest{Role: role, DeviceID: deviceID, OfficialName: name, JoinPIN: bout.JoinPIN}), &created)
	if r := o.post("/api/bouts/"+bout.ID+"/role-locks/approve", map[string]string{"request_id": created.RequestID}); r.status != http.StatusOK {
		t.Fatalf("approve %s: %d %s", role, r.status, r.raw)
	}
	r := dev.do(http.MethodGet, "/api/bouts/"+bout.ID+"/role-requests/"+created.RequestID, map[string]string{"X-Claim-Secret": created.ClaimSecret}, nil)
	if r.status != http.StatusOK {
		t.Fatalf("claim poll %s: %d %s", role, r.status, r.raw)
	}
	return r.body["token"].(string)
}

func (o *owner) hnsoToken(t *testing.T, bout service.BoutView) string {
	t.Helper()
	var g service.TokenGrant
	o.into(o.post("/api/bouts/"+bout.ID+"/hnso-token", map[string]string{}), &g)
	return g.Token
}

func (b *backend) command(t *testing.T, token, boutID string, cmd service.Command) service.CommandResult {
	t.Helper()
	result, err := b.svc.ApplyCommand(context.Background(), token, boutID, randomID(), cmd)
	must(t, err)
	return result
}

func (b *backend) commandErr(token, boutID string, cmd service.Command) error {
	_, err := b.svc.ApplyCommand(context.Background(), token, boutID, randomID(), cmd)
	return err
}

func (b *backend) count(t *testing.T, query string, args ...any) int {
	t.Helper()
	var n int
	must(t, b.pool.QueryRow(context.Background(), query, args...).Scan(&n))
	return n
}

func bearer(token string) map[string]string {
	return map[string]string{"Authorization": "Bearer " + token, "Idempotency-Key": randomID()}
}

type crew struct {
	sbo, sk1, sk2, plt1, plt2, pt, pbt string
}

func (o *owner) fullCrew(t *testing.T, bout service.BoutView) crew {
	t.Helper()
	return crew{
		sbo: o.claim(t, bout, "sbo", "laptop-sbo", "Alex"), sk1: o.claim(t, bout, "sk1", "phone-sk1", "Ben"),
		sk2: o.claim(t, bout, "sk2", "phone-sk2", "Cy"), plt1: o.claim(t, bout, "plt1", "tab-plt1", "Dee"),
		plt2: o.claim(t, bout, "plt2", "tab-plt2", "Eli"), pt: o.claim(t, bout, "pt", "tab-pt", "Fin"),
		pbt: o.claim(t, bout, "pbt", "tab-pbt", "Gil"),
	}
}
