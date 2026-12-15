package lambdart

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestServeReturnsErrorOnNon2xxInvocationPost(t *testing.T) {
	for _, tc := range []struct {
		name       string
		handlerErr error
		status     int
		body       string
		wantPath   string
	}{
		{"413 on /response", nil, http.StatusRequestEntityTooLarge, "payload too large", "/response"},
		{"500 on /error", errors.New("boom"), http.StatusInternalServerError, "runtime error", "/error"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.HasSuffix(r.URL.Path, "/invocation/next") {
					w.Header().Set("Lambda-Runtime-Aws-Request-Id", "req-1")
					_, _ = w.Write([]byte(`{}`))
					return
				}
				if strings.HasSuffix(r.URL.Path, tc.wantPath) {
					http.Error(w, tc.body, tc.status)
					return
				}
				http.NotFound(w, r)
			}))
			defer srv.Close()

			err := Serve(context.Background(), srv.URL, srv.Client(), func(context.Context, json.RawMessage) (any, error) {
				if tc.handlerErr != nil {
					return nil, tc.handlerErr
				}
				return map[string]string{"ok": "yes"}, nil
			})
			if err == nil {
				t.Fatalf("expected error for status %d on %s", tc.status, tc.wantPath)
			}
			if !strings.Contains(err.Error(), tc.body) {
				t.Fatalf("expected error to include body snippet %q, got %v", tc.body, err)
			}
		})
	}
}

func TestDecodeHTTPAPIRequestRemoteAddr(t *testing.T) {
	for _, tc := range []struct {
		name     string
		sourceIP string
		want     string
	}{
		{"ipv6", "2001:db8::1", "[2001:db8::1]:0"},
		{"ipv4", "198.51.100.7", "198.51.100.7:0"},
		{"empty", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := json.Marshal(map[string]any{
				"rawPath": "/api/time",
				"requestContext": map[string]any{
					"domainName": "bout.day",
					"http":       map[string]any{"method": "GET", "sourceIp": tc.sourceIP},
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			req, err := decodeHTTPAPIRequest(context.Background(), raw)
			if err != nil {
				t.Fatalf("decodeHTTPAPIRequest: %v", err)
			}
			if req.RemoteAddr != tc.want {
				t.Fatalf("RemoteAddr = %q, want %q", req.RemoteAddr, tc.want)
			}
		})
	}
}
