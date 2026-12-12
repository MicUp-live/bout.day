package contracts

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// Story: endpoints that hash passwords or open WebAuthn ceremonies for anonymous callers get the 5 req/s route throttle
// instead of falling through to the 200 req/s proxy route, so one client cannot pin the Lambda's concurrency on Argon2id.
func TestUnauthenticatedCredentialRoutesAreThrottled(t *testing.T) {
	tf, err := os.ReadFile("../../infra/apigateway.tf")
	must(t, err)
	block := regexp.MustCompile(`(?s)resource "aws_apigatewayv2_route" "auth" \{.*?toset\(\[(.*?)\]\)`).FindSubmatch(tf)
	if block == nil {
		t.Fatal("aws_apigatewayv2_route.auth must list its routes with toset([...])")
	}
	handlers, err := os.ReadFile("../../internal/service/http.go")
	must(t, err)
	for _, route := range []string{
		"POST /api/auth/login",
		"POST /api/auth/register",
		"POST /api/auth/recover",
		"POST /api/auth/passkeys/login/options",
		"POST /api/auth/passkeys/login/verify",
	} {
		if !strings.Contains(string(block[1]), `"`+route+`"`) {
			t.Fatalf("%s must be a throttled route in apigateway.tf", route)
		}
		if !strings.Contains(string(handlers), `mux.HandleFunc("`+route+`"`) {
			t.Fatalf("%s is throttled but no longer served by the API handler", route)
		}
	}
	settings := regexp.MustCompile(`(?s)dynamic "route_settings" \{\s*for_each = aws_apigatewayv2_route\.auth.*?throttling_rate_limit\s*=\s*5\b.*?throttling_burst_limit\s*=\s*10\b`)
	if !settings.Match(tf) {
		t.Fatal("every auth route must be throttled at 5 req/s with a burst of 10")
	}
}
