package contracts

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"jamline/internal/engine"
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

const (
	hnsoHeader = "X-Contract-HNSO"
	joinPIN    = "424242"
)

var (
	httpClient = &http.Client{Timeout: 10 * time.Second}
	yes, no    = ptr(true), ptr(false)
)

func ptr[T any](v T) *T { return &v }

type headerHNSO struct{}

func (headerHNSO) AuthorizeHNSO(r *http.Request, _ string) error {
	if r.Header.Get(hnsoHeader) != "logged-in" {
		return errors.New("no hnso session")
	}
	return nil
}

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

// newBackendWith lets a story pin the server clock or rotate token keys; handler settings come from the same hook.
func newBackendWith(t *testing.T, configure func(*service.Config, *service.HandlerConfig)) *backend {
	t.Helper()
	pool := backendPool(t)
	b := &backend{pool: pool, repo: dsql.New(pool), pub: &recordingBroadcaster{}}
	cfg := service.Config{Repo: b.repo, Broadcaster: b.pub, TokenKey: []byte(randomID() + randomID())}
	hcfg := service.HandlerConfig{HNSO: headerHNSO{}}
	if configure != nil {
		configure(&cfg, &hcfg)
	}
	svc, err := service.New(cfg)
	must(t, err)
	b.svc = svc
	b.api = httptest.NewServer(service.NewHandler(svc, hcfg))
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

func (b *backend) newBoutWith(t *testing.T, rules engine.Ruleset) string {
	t.Helper()
	id := "bout-" + randomID()
	must(t, b.svc.CreateBout(context.Background(), service.BoutSpec{
		ID: id, ShortCode: "c" + randomID(), LeagueID: "league-contract", Ruleset: rules, JoinPIN: joinPIN,
	}))
	return id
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

func randomID() string {
	buf := make([]byte, 8)
	_, _ = rand.Read(buf)
	return hex.EncodeToString(buf)
}

func (b *backend) newBout(t *testing.T) string {
	t.Helper()
	id := "bout-" + randomID()
	must(t, b.svc.CreateBout(context.Background(), service.BoutSpec{
		ID: id, ShortCode: "c" + randomID(), LeagueID: "league-contract", Ruleset: engine.StandardFlatTrackRules(), JoinPIN: joinPIN,
	}))
	return id
}

func (b *backend) lockRole(t *testing.T, boutID, role, deviceID, name string) string {
	t.Helper()
	ctx := context.Background()
	_, err := b.svc.RequestRole(ctx, boutID, service.RoleRequest{Role: role, DeviceID: deviceID, OfficialName: name, JoinPIN: joinPIN})
	must(t, err)
	approval, err := b.svc.ApproveRole(ctx, boutID, role, deviceID)
	must(t, err)
	return approval.Token
}

func (b *backend) command(t *testing.T, token, boutID string, cmd service.Command) service.CommandResult {
	t.Helper()
	result, err := b.svc.ApplyCommand(context.Background(), token, boutID, randomID(), cmd)
	must(t, err)
	return result
}

func (b *backend) post(t *testing.T, path string, headers map[string]string, body any) (*http.Response, map[string]any) {
	t.Helper()
	raw, err := json.Marshal(body)
	must(t, err)
	req, err := http.NewRequest(http.MethodPost, b.api.URL+path, bytes.NewReader(raw))
	must(t, err)
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := httpClient.Do(req)
	must(t, err)
	defer resp.Body.Close()
	var out map[string]any
	must(t, json.NewDecoder(resp.Body).Decode(&out))
	return resp, out
}

func (b *backend) eventCount(t *testing.T, boutID string) (count, maxSeq int64) {
	t.Helper()
	must(t, b.pool.QueryRow(context.Background(),
		`SELECT COUNT(*), COALESCE(MAX(seq), 0) FROM bout_events WHERE bout_id = $1`, boutID).Scan(&count, &maxSeq))
	return count, maxSeq
}

func bearer(token string) map[string]string {
	return map[string]string{"Authorization": "Bearer " + token, "Idempotency-Key": randomID()}
}
