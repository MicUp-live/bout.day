package contracts

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	v4 "github.com/aws/aws-sdk-go-v2/aws/signer/v4"

	"jamline/internal/pubsub"
	"jamline/internal/store/dsql"
)

var staticCreds = aws.CredentialsProviderFunc(func(context.Context) (aws.Credentials, error) {
	return aws.Credentials{AccessKeyID: "AKIDJAMLINETEST", SecretAccessKey: "secret-jamline-test"}, nil
})

type capturedPublish struct {
	header http.Header
	host   string
	body   []byte
}

// Story: after a commit the api Lambda fans the delta out with exactly one IAM-signed POST to AppSync Events; a rejected event surfaces as an error.
func TestCommitFanOutIsOneSignedAppSyncEventsPost(t *testing.T) {
	var got []capturedPublish
	reply := `{"failed":[],"successful":[{"identifier":"x","index":0}]}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if r.Method != http.MethodPost || r.URL.Path != "/event" {
			http.Error(w, "unexpected", http.StatusNotFound)
			return
		}
		got = append(got, capturedPublish{r.Header.Clone(), r.Host, body})
		_, _ = io.WriteString(w, reply)
	}))
	defer srv.Close()
	pub := pubsub.NewAppSyncEvents(srv.URL+"/event", "us-east-2", staticCreds, srv.Client())

	delta := map[string]any{"bout_id": "b1", "seq": 7}
	must(t, pub.Publish(context.Background(), "/bouts/b1/public", delta))
	if len(got) != 1 {
		t.Fatalf("one publish should be one POST, got %d", len(got))
	}
	var req struct {
		Channel string   `json:"channel"`
		Events  []string `json:"events"`
	}
	must(t, json.Unmarshal(got[0].body, &req))
	if req.Channel != "/bouts/b1/public" || len(req.Events) != 1 || req.Events[0] != `{"bout_id":"b1","seq":7}` {
		t.Fatalf("the body should carry the channel and one JSON-encoded event, got %s", got[0].body)
	}

	authz := got[0].header.Get("Authorization")
	date := got[0].header.Get("X-Amz-Date")
	if !strings.HasPrefix(authz, "AWS4-HMAC-SHA256 Credential=AKIDJAMLINETEST/"+date[:8]+"/us-east-2/appsync/aws4_request") {
		t.Fatalf("the POST should be SigV4-signed for appsync in us-east-2, got %q", authz)
	}
	signedAt, err := time.Parse("20060102T150405Z", date)
	must(t, err)
	check, err := http.NewRequest(http.MethodPost, srv.URL+"/event", bytes.NewReader(got[0].body))
	must(t, err)
	check.Host = got[0].host
	check.Header.Set("Content-Type", got[0].header.Get("Content-Type"))
	sum := sha256.Sum256(got[0].body)
	creds, err := staticCreds.Retrieve(context.Background())
	must(t, err)
	must(t, v4.NewSigner().SignHTTP(context.Background(), creds, check, hex.EncodeToString(sum[:]), "appsync", "us-east-2", signedAt))
	if check.Header.Get("Authorization") != authz {
		t.Fatal("the signature should cover exactly the posted body")
	}

	reply = `{"failed":[{"identifier":"x","index":0,"code":400,"errorMessage":"channel not allowed"}],"successful":[]}`
	if err := pub.Publish(context.Background(), "/bouts/b1/nso", delta); err == nil || !strings.Contains(err.Error(), "channel not allowed") {
		t.Fatalf("a rejected event should surface as an error, got %v", err)
	}
}

// Story: the Lambda connects to Aurora DSQL with a fresh IAM token per connection, never a stored password; admin and app users sign different actions.
func TestDSQLConnectionsAuthenticateWithFreshIAMTokens(t *testing.T) {
	const endpoint = "abcdefghijklmnopqrstuvwxyz.dsql.us-east-2.on.aws"
	for user, action := range map[string]string{"admin": "DbConnectAdmin", "jamline_api": "DbConnect"} {
		cfg, err := dsql.IAMPoolConfig(endpoint, "us-east-2", user, staticCreds)
		must(t, err)
		if cfg.ConnConfig.Host != endpoint || cfg.ConnConfig.Port != 5432 || cfg.ConnConfig.Database != "postgres" ||
			cfg.ConnConfig.User != user || cfg.ConnConfig.Password != "" || cfg.ConnConfig.TLSConfig == nil {
			t.Fatalf("the pool should target DSQL over TLS with no stored password, got %+v", cfg.ConnConfig)
		}
		if cfg.MaxConnLifetime >= time.Hour {
			t.Fatalf("connections should recycle before DSQL's one-hour limit, got %s", cfg.MaxConnLifetime)
		}
		must(t, cfg.BeforeConnect(context.Background(), cfg.ConnConfig))
		token, err := url.Parse("https://" + cfg.ConnConfig.Password)
		must(t, err)
		q := token.Query()
		if token.Host != endpoint || q.Get("Action") != action || q.Get("X-Amz-Signature") == "" ||
			!strings.Contains(q.Get("X-Amz-Credential"), "/us-east-2/dsql/aws4_request") {
			t.Fatalf("user %s should get a presigned %s token, got %q", user, action, cfg.ConnConfig.Password)
		}
	}
}
