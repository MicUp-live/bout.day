package wiring

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"

	"jamline/internal/awsapi"
)

func testAWSClient(endpoint string) *awsapi.Client {
	creds := aws.CredentialsProviderFunc(func(context.Context) (aws.Credentials, error) {
		return aws.Credentials{AccessKeyID: "AKIA", SecretAccessKey: "SECRET"}, nil
	})
	c := awsapi.New("us-east-2", creds)
	c.Endpoint = endpoint
	return c
}

func TestPublicRealtimeColdStartFailure(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "throttled", http.StatusTooManyRequests)
	}))
	defer srv.Close()

	env := &Env{AWS: testAWSClient(srv.URL)}
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	fetch := env.publicRealtimeAt("http.example", "rt.example", "/jamline/key", func() time.Time { return now })

	if _, err := fetch(context.Background()); err == nil {
		t.Fatal("expected cold-start SSM failure to return an error")
	}
}

func TestPublicRealtimeWarmStaleOnErrorFallback(t *testing.T) {
	var mode atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		switch mode.Load() {
		case 0:
			w.Header().Set("Content-Type", "application/x-amz-json-1.1")
			_, _ = w.Write([]byte(`{"Parameter":{"Value":"key-v1"}}`))
		case 1:
			http.Error(w, "ssm unavailable", http.StatusServiceUnavailable)
		default:
			w.Header().Set("Content-Type", "application/x-amz-json-1.1")
			_, _ = w.Write([]byte(`{"Parameter":{"Value":"key-v2"}}`))
		}
	}))
	defer srv.Close()

	env := &Env{AWS: testAWSClient(srv.URL)}
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	fetch := env.publicRealtimeAt("http.example", "rt.example", "/jamline/key", func() time.Time { return now })

	info, err := fetch(context.Background())
	if err != nil || info.APIKey != "key-v1" {
		t.Fatalf("warm fetch: info=%+v err=%v", info, err)
	}

	// Past the 5-minute TTL, an SSM failure serves the cached key instead of failing live requests.
	now = now.Add(6 * time.Minute)
	mode.Store(1)
	stale, err := fetch(context.Background())
	if err != nil {
		t.Fatalf("expected stale fallback on warm SSM error, got err=%v", err)
	}
	if stale.APIKey != "key-v1" || stale.HTTPDomain != "http.example" || stale.RealtimeDomain != "rt.example" {
		t.Fatalf("unexpected stale info: %+v", stale)
	}

	// Once SSM recovers, the next call refreshes to the rotated key.
	mode.Store(2)
	refreshed, err := fetch(context.Background())
	if err != nil || refreshed.APIKey != "key-v2" {
		t.Fatalf("refreshed fetch: info=%+v err=%v", refreshed, err)
	}
}
