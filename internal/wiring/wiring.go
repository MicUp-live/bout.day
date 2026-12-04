// Package wiring builds the service from environment variables, shared by the api and worker Lambdas and by local mode.
package wiring

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"jamline/internal/awsapi"
	"jamline/internal/pubsub"
	"jamline/internal/service"
	"jamline/internal/store/dsql"
)

const minKeyBytes = 32

// InLambda reports whether the process was started by the Lambda runtime rather than a developer.
func InLambda() bool { return os.Getenv("AWS_LAMBDA_RUNTIME_API") != "" }

type Env struct {
	Pool    *pgxpool.Pool
	Dialect dsql.Dialect
	AWS     *awsapi.Client
	Config  service.Config
	Handler service.HandlerConfig
}

// Load connects to PostgreSQL when JAMLINE_DATABASE_URL is set (local mode) or to Aurora DSQL as admin otherwise, and
// reads the signing key from JAMLINE_TOKEN_KEY locally or from the TOKEN_KEY_PARAM SecureString in AWS.
func Load(ctx context.Context) (*Env, error) {
	e := &Env{}
	region := os.Getenv("AWS_REGION")
	if region != "" {
		e.AWS = awsapi.New(region, awsapi.EnvCredentials)
	}
	if url := os.Getenv("JAMLINE_DATABASE_URL"); url != "" {
		pool, err := pgxpool.New(ctx, url)
		if err != nil {
			return nil, err
		}
		e.Pool, e.Dialect = pool, dsql.Postgres
	} else {
		endpoint := os.Getenv("DSQL_ENDPOINT")
		if endpoint == "" || e.AWS == nil {
			return nil, errors.New("set JAMLINE_DATABASE_URL, or DSQL_ENDPOINT and AWS_REGION")
		}
		cfg, err := dsql.IAMPoolConfig(endpoint, region, "admin", awsapi.EnvCredentials)
		if err != nil {
			return nil, err
		}
		if e.Pool, err = pgxpool.NewWithConfig(ctx, cfg); err != nil {
			return nil, err
		}
		e.Dialect = dsql.AuroraDSQL
	}
	key, err := e.secret(ctx, "JAMLINE_TOKEN_KEY", "TOKEN_KEY_PARAM")
	if err != nil {
		return nil, err
	}
	if len(key) < minKeyBytes || strings.HasPrefix(key, "PLACEHOLDER") {
		return nil, fmt.Errorf("token key must be at least %d bytes and not the OpenTofu placeholder", minKeyBytes)
	}
	e.Config = service.Config{Repo: dsql.New(e.Pool), TokenKey: []byte(key), DisableRegistration: os.Getenv("DISABLE_REGISTRATION") == "true"}
	if prev, _ := e.secret(ctx, "JAMLINE_PREVIOUS_TOKEN_KEY", "PREVIOUS_TOKEN_KEY_PARAM"); len(prev) >= minKeyBytes {
		e.Config.PreviousTokenKeys = [][]byte{[]byte(prev)}
	}
	if e.Handler.OriginVerifySecret, err = e.secret(ctx, "", "ORIGIN_VERIFY_PARAM"); err != nil {
		return nil, err
	}
	e.Handler.SiteOrigin = os.Getenv("SITE_ORIGIN")
	if domain := os.Getenv("APPSYNC_HTTP_DOMAIN"); domain != "" && e.AWS != nil {
		e.Config.Broadcaster = pubsub.NewAppSyncEvents("https://"+domain+"/event", region, awsapi.EnvCredentials, nil)
		e.Config.Realtime = e.publicRealtime(domain, os.Getenv("APPSYNC_REALTIME_DOMAIN"), os.Getenv("APPSYNC_PUBLIC_KEY_PARAM"))
	} else {
		e.Config.Broadcaster = discard{}
	}
	if bucket := os.Getenv("STATSBOOK_BUCKET"); bucket != "" && e.AWS != nil {
		e.Config.Objects = s3Objects{aws: e.AWS, sponsorBucket: os.Getenv("SITE_BUCKET"), statsbookBucket: bucket}
	}
	if queue := os.Getenv("STATSBOOK_QUEUE_URL"); queue != "" && e.AWS != nil {
		e.Config.Statsbooks = sqsQueue{aws: e.AWS, url: queue}
	}
	return e, nil
}

// secret prefers the plain local variable and otherwise reads the named SSM parameter; both empty is an empty secret.
func (e *Env) secret(ctx context.Context, localVar, paramVar string) (string, error) {
	if v := os.Getenv(localVar); localVar != "" && v != "" {
		return v, nil
	}
	name := os.Getenv(paramVar)
	if name == "" {
		return "", nil
	}
	if e.AWS == nil {
		return "", fmt.Errorf("%s is set but AWS_REGION is not", paramVar)
	}
	return e.AWS.Parameter(ctx, name)
}

// The public subscribe key rotates through SSM, so it is re-read every few minutes instead of once per cold start.
func (e *Env) publicRealtime(httpDomain, realtimeDomain, keyParam string) func(context.Context) (*service.RealtimeInfo, error) {
	var mu sync.Mutex
	var cached service.RealtimeInfo
	var fetched time.Time
	return func(ctx context.Context) (*service.RealtimeInfo, error) {
		mu.Lock()
		defer mu.Unlock()
		if time.Since(fetched) > 5*time.Minute {
			key, err := e.AWS.Parameter(ctx, keyParam)
			if err != nil {
				return nil, err
			}
			cached, fetched = service.RealtimeInfo{HTTPDomain: httpDomain, RealtimeDomain: realtimeDomain, APIKey: key}, time.Now()
		}
		info := cached
		return &info, nil
	}
}

type discard struct{}

func (discard) Publish(context.Context, string, any) error { return nil }

type s3Objects struct {
	aws                            *awsapi.Client
	sponsorBucket, statsbookBucket string
}

func (o s3Objects) PresignSponsorUpload(ctx context.Context, key, contentType string, maxBytes int64) (service.PresignedPost, error) {
	if o.sponsorBucket == "" {
		return service.PresignedPost{}, service.ErrUnavailable
	}
	p, err := o.aws.PresignPost(ctx, o.sponsorBucket, key, contentType, maxBytes, 10*time.Minute)
	return service.PresignedPost{URL: p.URL, Fields: p.Fields, AssetKey: key}, err
}

func (o s3Objects) PresignStatsbookDownload(ctx context.Context, key string) (string, error) {
	return o.aws.PresignGet(ctx, o.statsbookBucket, key, "statsbook.xlsx", 5*time.Minute)
}

type sqsQueue struct {
	aws *awsapi.Client
	url string
}

func (q sqsQueue) EnqueueStatsbook(ctx context.Context, boutID string) error {
	return q.aws.SendMessage(ctx, q.url, `{"bout_id":"`+boutID+`"}`)
}
