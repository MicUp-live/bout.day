package contracts

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"jamline/internal/awsapi"
	"jamline/internal/lambdart"
	"jamline/internal/service"
)

// fakeRuntime is the Lambda runtime API: it hands out queued events and records what each invocation posted back.
type fakeRuntime struct {
	mu      sync.Mutex
	events  []string
	results map[string]string
	done    chan struct{}
}

func (f *fakeRuntime) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch {
	case strings.HasSuffix(r.URL.Path, "/invocation/next"):
		if len(f.events) == 0 {
			close(f.done)
			http.Error(w, "drained", http.StatusGone)
			return
		}
		id := "req-" + string(rune('a'+len(f.results)))
		f.results[id] = ""
		w.Header().Set("Lambda-Runtime-Aws-Request-Id", id)
		w.Header().Set("Lambda-Runtime-Deadline-Ms", "9999999999999")
		_, _ = io.WriteString(w, f.events[0])
		f.events = f.events[1:]
	default:
		parts := strings.Split(r.URL.Path, "/")
		body, _ := io.ReadAll(r.Body)
		f.results[parts[len(parts)-2]] = parts[len(parts)-1] + " " + string(body)
		w.WriteHeader(http.StatusAccepted)
	}
}

func runLambda(t *testing.T, h lambdart.Handler, events ...string) map[string]string {
	t.Helper()
	rt := &fakeRuntime{events: events, results: map[string]string{}, done: make(chan struct{})}
	srv := httptest.NewServer(rt)
	defer srv.Close()
	err := lambdart.Serve(context.Background(), srv.URL, srv.Client(), h)
	if err == nil || !strings.Contains(err.Error(), "410") {
		t.Fatalf("runtime loop should stop when the fake API drains, got %v", err)
	}
	return rt.results
}

func httpAPIEvent(method, path, body string, headers map[string]string, cookies ...string) string {
	ev := map[string]any{
		"version": "2.0", "rawPath": path, "rawQueryString": "", "headers": headers, "cookies": cookies, "body": body,
		"isBase64Encoded": false,
		"requestContext":  map[string]any{"domainName": "api.example", "http": map[string]string{"method": method, "sourceIp": "203.0.113.9"}},
	}
	raw, _ := json.Marshal(ev)
	return string(raw)
}

// Story: the api Lambda receives API Gateway HTTP API events; a Head NSO registers (Set-Cookie travels in the v2
// cookies list), the next event carries that cookie back and /me answers, and a panicking handler reports an error
// invocation instead of killing the runtime loop.
func TestAPILambdaServesHTTPAPIEventsThroughTheRuntimeLoop(t *testing.T) {
	b := newBackend(t)
	h := lambdart.HTTPAPI(service.NewHandler(b.svc, service.HandlerConfig{}))
	email := "lambda-" + randomID() + "@example.org"
	json1 := map[string]string{"content-type": "application/json", "sec-fetch-site": "same-origin"}
	out := runLambda(t, h, httpAPIEvent("POST", "/api/auth/register", `{"email":"`+email+`","password":"`+ownerPassword+`"}`, json1))
	var res lambdart.HTTPAPIResponse
	must(t, json.Unmarshal([]byte(strings.TrimPrefix(out["req-a"], "response ")), &res))
	if res.StatusCode != http.StatusOK || len(res.Cookies) != 2 || !strings.Contains(res.Cookies[0], "HttpOnly") ||
		!strings.HasPrefix(res.Cookies[1], service.SignedInCookie+"=1;") {
		t.Fatalf("register over HTTP API: %+v", res)
	}
	cookie, _, _ := strings.Cut(res.Cookies[0], ";")
	out = runLambda(t, h, httpAPIEvent("GET", "/api/auth/me", "", map[string]string{}, cookie))
	if !strings.Contains(out["req-a"], email) {
		t.Fatalf("/me with the cookie from the cookies list: %s", out["req-a"])
	}
	boom := func(context.Context, json.RawMessage) (any, error) { panic("boom") }
	out = runLambda(t, boom, `{}`)
	if !strings.HasPrefix(out["req-a"], "error ") || !strings.Contains(out["req-a"], "boom") {
		t.Fatalf("a panic must post an invocation error: %q", out["req-a"])
	}
}

// Story: AppSync Events invokes cmd/appsync-auth with its raw authorizer event; the authorizer verifies the role token
// with the shared key only and answers isAuthorized/handlerContext/ttlOverride, denying malformed events.
func TestAppSyncAuthorizerEventContract(t *testing.T) {
	key := []byte(randomID() + randomID() + randomID())
	b := newBackendWith(t, func(c *service.Config, _ *service.HandlerConfig) { c.TokenKey = key })
	o := b.newOwner(t)
	bout := o.newBout(t)
	pt := o.claim(t, bout, "pt", "tablet", "Fin")
	auth, err := service.NewRealtimeAuthorizer(key)
	must(t, err)
	event := func(op, channel string) []byte {
		raw, _ := json.Marshal(map[string]any{"authorizationToken": pt, "requestContext": map[string]any{
			"operation": op, "channel": channel, "channelNamespaceName": strings.Split(channel+"/", "/")[1], "apiId": "x"}})
		return raw
	}
	d := auth.HandleEvent(event("EVENT_SUBSCRIBE", "/nso/"+bout.ID))
	raw, _ := json.Marshal(d)
	if string(raw) != `{"isAuthorized":true,"handlerContext":{"bout_id":"`+bout.ID+`","role":"pt"},"ttlOverride":0}` {
		t.Fatalf("authorizer response shape: %s", raw)
	}
	if auth.HandleEvent(event("EVENT_SUBSCRIBE", "/hnso/"+bout.ID)).Authorized || auth.HandleEvent([]byte("{")).Authorized {
		t.Fatal("hnso channel and malformed events must be denied")
	}
	other, err := service.NewRealtimeAuthorizer([]byte(randomID() + randomID() + randomID()))
	must(t, err)
	if other.HandleEvent(event("EVENT_CONNECT", "")).Authorized {
		t.Fatal("a token signed with another key must not connect")
	}
}

type capturedAWS struct {
	method, path, target, auth, contentType string
	body                                    []byte
}

func fakeAWS(t *testing.T, reply string) (*awsapi.Client, *[]capturedAWS) {
	var got []capturedAWS
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		got = append(got, capturedAWS{r.Method, r.URL.Path, r.Header.Get("X-Amz-Target"), r.Header.Get("Authorization"), r.Header.Get("Content-Type"), body})
		_, _ = io.WriteString(w, reply)
	}))
	t.Cleanup(srv.Close)
	c := awsapi.New("us-east-2", staticCreds)
	c.Endpoint, c.HTTP = srv.URL, srv.Client()
	c.Now = func() time.Time { return time.Date(2026, 12, 4, 15, 0, 0, 0, time.UTC) }
	return c, &got
}

// Story: at cold start the Lambdas read the signing key from an SSM SecureString, and finalize enqueues the StatsBook
// job on SQS; both are single SigV4-signed awsJson calls naming the operation in X-Amz-Target.
func TestSSMAndSQSAreSignedAWSJSONCalls(t *testing.T) {
	c, got := fakeAWS(t, `{"Parameter":{"Name":"/prod/jamline/token-key","Value":"s3cret"}}`)
	v, err := c.Parameter(context.Background(), "/prod/jamline/token-key")
	must(t, err)
	if v != "s3cret" {
		t.Fatalf("parameter value %q", v)
	}
	must(t, c.SendMessage(context.Background(), "https://sqs.us-east-2.amazonaws.com/1/q", `{"bout_id":"b1"}`))
	want := []struct{ target, ct, scope, body string }{
		{"AmazonSSM.GetParameter", "application/x-amz-json-1.1", "/us-east-2/ssm/", `"WithDecryption":true`},
		{"AmazonSQS.SendMessage", "application/x-amz-json-1.0", "/us-east-2/sqs/", `"MessageBody":"{\"bout_id\":\"b1\"}"`},
	}
	for i, w := range want {
		g := (*got)[i]
		if g.target != w.target || g.contentType != w.ct || !strings.Contains(g.auth, "AKIDJAMLINETEST/20261204"+w.scope) || !strings.Contains(string(g.body), w.body) {
			t.Fatalf("call %d: %+v %s", i, g, g.body)
		}
	}
}

// Story: the Head NSO's browser uploads a sponsor logo straight to S3 with a presigned POST whose policy pins the key,
// type, and size; the StatsBook downloads through a 5-minute presigned GET; the worker writes the .xlsx with a signed PUT.
func TestS3PresignedPostGetAndPut(t *testing.T) {
	c, got := fakeAWS(t, "")
	post, err := c.PresignPost(context.Background(), "site", "sponsors/u1/logo.webp", "image/webp", 512000, 10*time.Minute)
	must(t, err)
	f := post.Fields
	if f["key"] != "sponsors/u1/logo.webp" || f["Content-Type"] != "image/webp" || f["x-amz-algorithm"] != "AWS4-HMAC-SHA256" {
		t.Fatalf("fields %+v", f)
	}
	policy, err := base64.StdEncoding.DecodeString(f["policy"])
	must(t, err)
	for _, want := range []string{`["content-length-range",1,512000]`, `{"bucket":"site"}`, `{"key":"sponsors/u1/logo.webp"}`, `"expiration":"2026-12-04T15:10:00Z"`} {
		if !strings.Contains(string(policy), want) {
			t.Fatalf("policy %s lacks %s", policy, want)
		}
	}
	k := []byte("AWS4secret-jamline-test")
	for _, part := range []string{"20261204", "us-east-2", "s3", "aws4_request", f["policy"]} {
		m := hmac.New(sha256.New, k)
		m.Write([]byte(part))
		k = m.Sum(nil)
	}
	if hex.EncodeToString(k) != f["x-amz-signature"] {
		t.Fatal("policy signature does not verify with the SigV4 signing key")
	}
	link, err := c.PresignGet(context.Background(), "statsbooks", "statsbooks/b1.xlsx", "statsbook.xlsx", 5*time.Minute)
	must(t, err)
	u, err := url.Parse(link)
	must(t, err)
	q := u.Query()
	if u.Path != "/statsbooks/statsbooks/b1.xlsx" || q.Get("X-Amz-Expires") != "300" || q.Get("X-Amz-Signature") == "" ||
		!strings.Contains(q.Get("response-content-disposition"), "statsbook.xlsx") {
		t.Fatalf("presigned GET %s", link)
	}
	must(t, c.PutObject(context.Background(), "statsbooks", "statsbooks/b1.xlsx", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", []byte("PK")))
	g := (*got)[0]
	if g.method != http.MethodPut || g.path != "/statsbooks/statsbooks/b1.xlsx" || !strings.Contains(g.auth, "/us-east-2/s3/aws4_request") || string(g.body) != "PK" {
		t.Fatalf("put %+v", g)
	}
}
