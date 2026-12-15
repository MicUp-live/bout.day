// Package wiring builds the service from environment variables, shared by the api and worker Lambdas and by local mode.
package wiring

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path"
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
	success := false
	defer func() {
		if !success && e.Pool != nil {
			e.Pool.Close()
		}
	}()
	if err := e.loadPool(ctx, region); err != nil {
		return nil, err
	}
	if err := e.loadSecrets(ctx); err != nil {
		return nil, err
	}
	e.configureAWS(region)
	success = true
	return e, nil
}

func (e *Env) loadPool(ctx context.Context, region string) error {
	if url := os.Getenv("JAMLINE_DATABASE_URL"); url != "" {
		pool, err := pgxpool.New(ctx, url)
		if err != nil {
			return err
		}
		e.Pool, e.Dialect = pool, dsql.Postgres
		return nil
	}
	endpoint := os.Getenv("DSQL_ENDPOINT")
	if endpoint == "" || e.AWS == nil {
		return errors.New("set JAMLINE_DATABASE_URL, or DSQL_ENDPOINT and AWS_REGION")
	}
	cfg, err := dsql.IAMPoolConfig(endpoint, region, "admin", awsapi.EnvCredentials)
	if err != nil {
		return err
	}
	if e.Pool, err = pgxpool.NewWithConfig(ctx, cfg); err != nil {
		return err
	}
	e.Dialect = dsql.AuroraDSQL
	return nil
}

func (e *Env) loadSecrets(ctx context.Context) error {
	key, err := e.secret(ctx, "JAMLINE_TOKEN_KEY", "TOKEN_KEY_PARAM")
	if err != nil {
		return err
	}
	if len(key) < minKeyBytes || strings.HasPrefix(key, "PLACEHOLDER") {
		return fmt.Errorf("token key must be at least %d bytes and not the OpenTofu placeholder", minKeyBytes)
	}
	e.Config = service.Config{Repo: dsql.New(e.Pool), TokenKey: []byte(key), DisableRegistration: os.Getenv("DISABLE_REGISTRATION") == "true"}
	if prev, prevErr := e.secret(ctx, "JAMLINE_PREVIOUS_TOKEN_KEY", "PREVIOUS_TOKEN_KEY_PARAM"); prevErr != nil {
		slog.WarnContext(ctx, "failed to load previous token key", "error", prevErr)
	} else if len(prev) >= minKeyBytes {
		e.Config.PreviousTokenKeys = [][]byte{[]byte(prev)}
	}
	e.Handler.OriginVerifySecret, err = e.secret(ctx, "", "ORIGIN_VERIFY_PARAM")
	if err != nil {
		return err
	}
	e.Handler.SiteOrigin = os.Getenv("SITE_ORIGIN")
	return nil
}

func (e *Env) configureAWS(region string) {
	if domain := os.Getenv("APPSYNC_HTTP_DOMAIN"); domain != "" && e.AWS != nil {
		e.Config.Broadcaster = pubsub.NewAppSyncEvents("https://"+domain+"/event", region, awsapi.EnvCredentials, nil)
		if keyParam := os.Getenv("APPSYNC_PUBLIC_KEY_PARAM"); keyParam != "" {
			e.Config.Realtime = e.publicRealtime(domain, os.Getenv("APPSYNC_REALTIME_DOMAIN"), keyParam)
		}
	} else {
		e.Config.Broadcaster = discard{}
	}
	if bucket := os.Getenv("STATSBOOK_BUCKET"); bucket != "" && e.AWS != nil {
		e.Config.Objects = NewS3Objects(e.AWS, os.Getenv("SITE_BUCKET"), bucket)
	}
	if queue := os.Getenv("STATSBOOK_QUEUE_URL"); queue != "" && e.AWS != nil {
		e.Config.Statsbooks = sqsQueue{aws: e.AWS, url: queue}
	}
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
	return e.publicRealtimeAt(httpDomain, realtimeDomain, keyParam, time.Now)
}

func (e *Env) publicRealtimeAt(httpDomain, realtimeDomain, keyParam string, now func() time.Time) func(context.Context) (*service.RealtimeInfo, error) {
	if keyParam == "" {
		return func(context.Context) (*service.RealtimeInfo, error) { return nil, nil }
	}
	var mu sync.Mutex
	var cached service.RealtimeInfo
	var fetched time.Time
	return func(ctx context.Context) (*service.RealtimeInfo, error) {
		mu.Lock()
		defer mu.Unlock()
		if fetched.IsZero() || now().Sub(fetched) > 5*time.Minute {
			key, err := e.AWS.Parameter(ctx, keyParam)
			if err != nil {
				// Keep serving the warm key during transient SSM throttles/errors; fail only on cold start.
				if !fetched.IsZero() {
					slog.WarnContext(ctx, "ssm public realtime key refresh failed; serving stale key", "param", keyParam, "error", err)
					info := cached
					return &info, nil
				}
				return nil, err
			}
			cached, fetched = service.RealtimeInfo{HTTPDomain: httpDomain, RealtimeDomain: realtimeDomain, APIKey: key}, now()
		}
		info := cached
		return &info, nil
	}
}

type discard struct{}

func (discard) Publish(context.Context, string, any) error { return nil }

func NewS3Objects(aws *awsapi.Client, sponsorBucket, statsbookBucket string) service.ObjectStore {
	return s3Objects{aws: aws, sponsorBucket: sponsorBucket, statsbookBucket: statsbookBucket}
}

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

func (o s3Objects) DeleteSponsorAsset(ctx context.Context, key string) error {
	if o.sponsorBucket == "" {
		return service.ErrUnavailable
	}
	return o.aws.DeleteObject(ctx, o.sponsorBucket, key)
}

func (o s3Objects) PresignStatsbookDownload(ctx context.Context, key string) (string, error) {
	return o.aws.PresignGet(ctx, o.statsbookBucket, key, path.Base(key), 5*time.Minute)
}

func (o s3Objects) DeleteStatsbookExport(ctx context.Context, key string) error {
	if o.statsbookBucket == "" {
		return service.ErrUnavailable
	}
	return o.aws.DeleteObject(ctx, o.statsbookBucket, key)
}

func (o s3Objects) PutStatsbookTemplate(ctx context.Context, key string, body []byte) error {
	if o.statsbookBucket == "" {
		return service.ErrUnavailable
	}
	return o.aws.PutObject(ctx, o.statsbookBucket, key, "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", body)
}

func (o s3Objects) DeleteStatsbookTemplate(ctx context.Context, key string) error {
	return o.DeleteStatsbookExport(ctx, key)
}

type sqsQueue struct {
	aws *awsapi.Client
	url string
}

func (q sqsQueue) EnqueueStatsbook(ctx context.Context, job service.StatsbookJob) error {
	body, err := json.Marshal(job)
	if err != nil {
		return err
	}
	return q.aws.SendMessage(ctx, q.url, string(body))
}
