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

// Story: cost-abuse guardrails bound default API throughput, throttle upload-url/time routes, avoid vended-log
// amplification, cache 404s briefly at CloudFront, and alert on 5-minute request spikes.
func TestCostAbuseInfraGuardrails(t *testing.T) {
	apigw, err := os.ReadFile("../../infra/apigateway.tf")
	must(t, err)
	handlers, err := os.ReadFile("../../internal/service/http.go")
	must(t, err)

	for _, route := range []string{"POST /api/sponsors/upload-url", "GET /api/time"} {
		if !strings.Contains(string(apigw), `route_key = "`+route+`"`) {
			t.Fatalf("%s must have an explicit throttled route in apigateway.tf", route)
		}
		if !strings.Contains(string(handlers), `mux.HandleFunc("`+route+`"`) {
			t.Fatalf("%s is throttled but no longer served by the API handler", route)
		}
	}
	if strings.Contains(string(apigw), "access_log_settings") {
		t.Fatal("apigateway.tf must not enable access_log_settings (vended-log flood amplification)")
	}
	defaultThrottle := regexp.MustCompile(`(?s)default_route_settings\s*\{\s*throttling_rate_limit\s*=\s*40\b\s*throttling_burst_limit\s*=\s*80\b`)
	if !defaultThrottle.Match(apigw) {
		t.Fatal("apigateway.tf default_route_settings must cap traffic at 40 req/s (burst 80)")
	}

	cf, err := os.ReadFile("../../infra/cloudfront.tf")
	must(t, err)
	cf404 := regexp.MustCompile(`(?s)for_each\s*=\s*toset\(\[400,\s*404,\s*405,\s*414,\s*416\]\).*?error_caching_min_ttl\s*=\s*5\b`)
	if !cf404.Match(cf) {
		t.Fatal("cloudfront.tf must cache 400/404/405/414/416 responses for 5s")
	}

	mon, err := os.ReadFile("../../infra/monitoring.tf")
	must(t, err)
	for _, alarm := range []string{"api_lambda_invocations_spike", "apigateway_requests_spike"} {
		if !strings.Contains(string(mon), `resource "aws_cloudwatch_metric_alarm" "`+alarm+`"`) {
			t.Fatalf("monitoring.tf missing spike alarm %s", alarm)
		}
	}

	tfvars, err := os.ReadFile("../../infra/prod.tfvars")
	must(t, err)
	if !strings.Contains(string(tfvars), "activate_cost_allocation_tag = true") {
		t.Fatal("prod.tfvars must enable activate_cost_allocation_tag = true")
	}
}
