package contracts

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"jamline/internal/awsapi"
	"jamline/internal/service"
)

// Story: per-owner team (50) and sponsor (30) caps reject unbounded creation with 429 while still allowing edits to
// existing sponsors when already at the cap.
func TestTeamAndSponsorQuotas(t *testing.T) {
	b := newBackendWith(t, func(c *service.Config, _ *service.HandlerConfig) { c.Objects = &fakeObjects{} })
	o := b.newOwner(t)

	// newOwner already created home and away teams (2 of 50).
	for i := 2; i < 50; i++ {
		r := o.post("/api/teams", service.TeamInput{Name: fmt.Sprintf("Team %d", i), ColorHex: "#1E293B"})
		if r.status != http.StatusCreated {
			t.Fatalf("team %d: got %d %s", i, r.status, r.raw)
		}
	}
	if r := o.post("/api/teams", service.TeamInput{Name: "Team 51", ColorHex: "#1E293B"}); r.status != http.StatusTooManyRequests {
		t.Fatalf("51st team must return 429, got %d %s", r.status, r.raw)
	}

	var up service.PresignedPost
	o.into(o.post("/api/sponsors/upload-url", map[string]any{"content_type": "image/png", "content_length": 1024}), &up)
	prefix := up.AssetKey[:strings.LastIndex(up.AssetKey, "/")+1]

	var firstID string
	for i := range 30 {
		var sp service.SponsorView
		r := o.post("/api/sponsors", map[string]any{
			"name":      fmt.Sprintf("Sponsor %d", i),
			"tier":      "banner",
			"asset_key": fmt.Sprintf("%s%08x.png", prefix, i+1),
		})
		if r.status != http.StatusCreated && r.status != http.StatusOK {
			t.Fatalf("sponsor %d: got %d %s", i, r.status, r.raw)
		}
		o.into(r, &sp)
		if i == 0 {
			firstID = sp.SponsorID
		}
	}
	if r := o.post("/api/sponsors", map[string]any{
		"name":      "Sponsor 31",
		"tier":      "banner",
		"asset_key": fmt.Sprintf("%s%08x.png", prefix, 99),
	}); r.status != http.StatusTooManyRequests {
		t.Fatalf("31st sponsor must return 429, got %d %s", r.status, r.raw)
	}
	// Updating an existing sponsor at the cap still succeeds.
	if r := o.post("/api/sponsors", map[string]any{
		"sponsor_id": firstID,
		"name":       "Sponsor 0 Updated",
		"tier":       "banner",
		"asset_key":  fmt.Sprintf("%s%08x.png", prefix, 1),
	}); r.status != http.StatusCreated && r.status != http.StatusOK {
		t.Fatalf("updating existing sponsor at cap must succeed, got %d %s", r.status, r.raw)
	}
}

// Story: an owner can mint at most 15 sponsor upload URLs per 10-minute window; once the window rolls over, uploads resume.
func TestSponsorUploadRateLimit(t *testing.T) {
	now := time.Date(2026, 12, 14, 20, 0, 0, 0, time.UTC)
	b := newBackendWith(t, func(c *service.Config, _ *service.HandlerConfig) {
		c.Objects = &fakeObjects{}
		c.Now = func() time.Time { return now }
	})
	o := b.newOwner(t)

	for i := range 15 {
		if r := o.post("/api/sponsors/upload-url", map[string]any{"content_type": "image/png", "content_length": 1024}); r.status != http.StatusOK {
			t.Fatalf("upload-url %d: got %d %s", i, r.status, r.raw)
		}
	}
	if r := o.post("/api/sponsors/upload-url", map[string]any{"content_type": "image/png", "content_length": 1024}); r.status != http.StatusTooManyRequests {
		t.Fatalf("16th upload-url must return 429, got %d %s", r.status, r.raw)
	}

	now = now.Add(11 * time.Minute)
	if r := o.post("/api/sponsors/upload-url", map[string]any{"content_type": "image/png", "content_length": 1024}); r.status != http.StatusOK {
		t.Fatalf("upload-url after window expiry must succeed, got %d %s", r.status, r.raw)
	}
}

// Story: spraying 1,050 fake usernames at account recovery cannot evict an active lockout on a real account.
func TestRecoveryLockoutSurvivesFakeUsernameFlood(t *testing.T) {
	now := time.Date(2026, 12, 14, 20, 0, 0, 0, time.UTC)
	b := newBackendWith(t, func(c *service.Config, _ *service.HandlerConfig) {
		c.Now = func() time.Time { return now }
	})
	o := b.newOwner(t)
	attacker := b.browser(t)

	for range 10 {
		if r := attacker.post("/api/auth/recover", map[string]string{
			"email": o.email, "recovery_code": "AAAA-BBBB-CCCC", "new_password": "new-password-1234",
		}); r.status != http.StatusUnauthorized {
			t.Fatalf("failed recovery attempt: got %d %s", r.status, r.raw)
		}
	}
	if r := attacker.post("/api/auth/recover", map[string]string{
		"email": o.email, "recovery_code": "AAAA-BBBB-CCCC", "new_password": "new-password-1234",
	}); r.status != http.StatusTooManyRequests {
		t.Fatalf("11th attempt must lock account with 429, got %d %s", r.status, r.raw)
	}

	for i := range 1050 {
		r := attacker.post("/api/auth/recover", map[string]string{
			"email": fmt.Sprintf("flood-%d@example.org", i), "recovery_code": "AAAA-BBBB-CCCC", "new_password": "new-password-1234",
		})
		if r.status != http.StatusUnauthorized {
			t.Fatalf("flood attempt %d: got %d %s", i, r.status, r.raw)
		}
	}

	if r := attacker.post("/api/auth/recover", map[string]string{
		"email": o.email, "recovery_code": "AAAA-BBBB-CCCC", "new_password": "new-password-1234",
	}); r.status != http.StatusTooManyRequests {
		t.Fatalf("real account lockout must survive fake-username flood, got %d %s", r.status, r.raw)
	}
}

// Story: awsapi.Client reuses a shared default HTTP client when HTTP is nil so consecutive AWS calls keep-alive.
func TestAWSAPIClientReusesDefaultHTTPClient(t *testing.T) {
	var remoteAddrs atomic.Int64
	var firstAddr string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if firstAddr == "" {
			firstAddr = r.RemoteAddr
			remoteAddrs.Store(1)
		} else if r.RemoteAddr != firstAddr {
			remoteAddrs.Add(1)
		}
		w.Header().Set("Content-Type", "application/x-amz-json-1.1")
		_, _ = w.Write([]byte(`{"Parameter":{"Value":"ok"}}`))
	}))
	defer srv.Close()

	c := awsapi.New("us-east-2", staticCreds)
	c.Endpoint = srv.URL
	for i := range 2 {
		val, err := c.Parameter(context.Background(), "/prod/jamline/test")
		if err != nil || val != "ok" {
			t.Fatalf("call %d: val=%q err=%v", i, val, err)
		}
	}
	if got := remoteAddrs.Load(); got != 1 {
		t.Fatalf("expected shared default HTTP client to reuse 1 TCP connection, saw %d", got)
	}
}
