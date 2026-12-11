package contracts

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"jamline/internal/lambdart"
	"jamline/internal/logging"
	"jamline/internal/service"
	"jamline/internal/store/dsql"
)

// captureJSONLogs routes the default logger through the Lambda JSON handler into a buffer for one story.
func captureJSONLogs(t *testing.T, level slog.Level) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(logging.New(&buf, "json", level))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return &buf
}

func logRecords(t *testing.T, buf *bytes.Buffer) []map[string]any {
	t.Helper()
	var out []map[string]any
	sc := bufio.NewScanner(bytes.NewReader(buf.Bytes()))
	for sc.Scan() {
		var rec map[string]any
		if err := json.Unmarshal(sc.Bytes(), &rec); err != nil {
			t.Fatalf("log line is not JSON: %q", sc.Text())
		}
		out = append(out, rec)
	}
	return out
}

func findRecord(recs []map[string]any, msg string) map[string]any {
	for _, r := range recs {
		if r["msg"] == msg {
			return r
		}
	}
	return nil
}

// Story: inside Lambda every log line is one JSON object, and anything logged while serving an invocation (including
// the runtime's own "invocation failed") carries that invocation's Lambda request_id, so CloudWatch Logs Insights can
// pull every line for one failing request.
func TestLambdaLogsAreJSONTaggedWithTheInvocationRequestID(t *testing.T) {
	buf := captureJSONLogs(t, slog.LevelInfo)
	h := func(ctx context.Context, raw json.RawMessage) (any, error) {
		slog.InfoContext(ctx, "handling", "bytes", len(raw))
		if strings.Contains(string(raw), "fail") {
			return nil, errors.New("store down")
		}
		return map[string]bool{"ok": true}, nil
	}
	runLambda(t, h, `{"n":1}`, `{"fail":true}`)
	recs := logRecords(t, buf)
	var handled []string
	for _, r := range recs {
		if r["msg"] == "handling" {
			handled = append(handled, r["request_id"].(string))
		}
	}
	if strings.Join(handled, ",") != "req-a,req-b" {
		t.Fatalf("each invocation's log lines carry its own request_id, got %v\n%s", handled, buf)
	}
	failed := findRecord(recs, "invocation failed")
	if failed == nil || failed["request_id"] != "req-b" || failed["error"] != "store down" || failed["level"] != "ERROR" {
		t.Fatalf("invocation failed line: %v", failed)
	}
}

// Story: an unexpected API failure answers a bare 500 INTERNAL plus the request_id, and the error log for it carries
// the same request_id with method and path (never the query string), so a Head NSO's bug report finds the log line.
func TestInternalAPIErrorsShareARequestIDWithTheirLogLine(t *testing.T) {
	buf := captureJSONLogs(t, slog.LevelInfo)
	pool, err := pgxpool.New(context.Background(), "postgres://jamline@127.0.0.1:1/jamline?sslmode=disable&connect_timeout=1")
	must(t, err)
	t.Cleanup(pool.Close)
	svc, err := service.New(service.Config{Repo: dsql.New(pool), Broadcaster: &recordingBroadcaster{}, TokenKey: []byte(randomID() + randomID() + randomID())})
	must(t, err)
	h := lambdart.HTTPAPI(service.NewHandler(svc, service.HandlerConfig{}))
	ev := map[string]any{
		"version": "2.0", "rawPath": "/api/auth/register", "rawQueryString": "invite=secret-code",
		"headers":        map[string]string{"content-type": "application/json", "sec-fetch-site": "same-origin"},
		"body":           `{"email":"down-` + randomID() + `@example.org","password":"` + ownerPassword + `"}`,
		"requestContext": map[string]any{"domainName": "api.example", "http": map[string]string{"method": "POST", "sourceIp": "203.0.113.9"}},
	}
	raw, _ := json.Marshal(ev)
	out := runLambda(t, h, string(raw))

	var res lambdart.HTTPAPIResponse
	must(t, json.Unmarshal([]byte(strings.TrimPrefix(out["req-a"], "response ")), &res))
	var body map[string]string
	must(t, json.Unmarshal([]byte(res.Body), &body))
	if res.StatusCode != http.StatusInternalServerError || body["error"] != "INTERNAL" || body["request_id"] != "req-a" || body["message"] != "" {
		t.Fatalf("500 body must be INTERNAL plus request_id and no internal message: %d %s", res.StatusCode, res.Body)
	}
	rec := findRecord(logRecords(t, buf), "request failed")
	if rec == nil || rec["request_id"] != "req-a" || rec["method"] != "POST" || rec["path"] != "/api/auth/register" || rec["error"] == "" {
		t.Fatalf("request failed log line: %v\n%s", rec, buf)
	}
	if strings.Contains(buf.String(), "secret-code") {
		t.Fatalf("logs must never include the query string:\n%s", buf)
	}
}

// Story: client errors keep their message and never expose a request_id, so 4xx bodies stay unchanged.
func TestClientErrorsCarryNoRequestID(t *testing.T) {
	captureJSONLogs(t, slog.LevelInfo)
	b := newBackend(t)
	h := lambdart.HTTPAPI(service.NewHandler(b.svc, service.HandlerConfig{}))
	out := runLambda(t, h, httpAPIEvent("GET", "/api/auth/me", "", map[string]string{}))
	var res lambdart.HTTPAPIResponse
	must(t, json.Unmarshal([]byte(strings.TrimPrefix(out["req-a"], "response ")), &res))
	if res.StatusCode != http.StatusUnauthorized || strings.Contains(res.Body, "request_id") {
		t.Fatalf("401 body: %d %s", res.StatusCode, res.Body)
	}
}

// Story: LOG_LEVEL tunes verbosity without a redeploy of code (debug while chasing a bout-night issue, warn to cut
// CloudWatch cost); unknown values fall back to info, and text output stays the local default.
func TestLogLevelAndFormatSelection(t *testing.T) {
	for in, want := range map[string]slog.Level{"debug": slog.LevelDebug, " WARN ": slog.LevelWarn, "warning": slog.LevelWarn,
		"error": slog.LevelError, "info": slog.LevelInfo, "": slog.LevelInfo, "loud": slog.LevelInfo} {
		if got := logging.ParseLevel(in); got != want {
			t.Fatalf("ParseLevel(%q) = %v, want %v", in, got, want)
		}
	}
	var buf bytes.Buffer
	l := logging.New(&buf, "json", logging.ParseLevel("warn"))
	ctx := logging.WithRequestID(context.Background(), "req-z")
	l.InfoContext(ctx, "quiet")
	l.With("bout_id", "b1").WarnContext(ctx, "loud")
	recs := logRecords(t, &buf)
	if len(recs) != 1 || recs[0]["msg"] != "loud" || recs[0]["request_id"] != "req-z" || recs[0]["bout_id"] != "b1" {
		t.Fatalf("warn level keeps only warn+ with request_id and attrs: %v", recs)
	}
	buf.Reset()
	logging.New(&buf, "", slog.LevelInfo).InfoContext(context.Background(), "local")
	if strings.HasPrefix(buf.String(), "{") || !strings.Contains(buf.String(), "msg=local") || strings.Contains(buf.String(), "request_id") {
		t.Fatalf("text handler without request context: %q", buf.String())
	}
}
