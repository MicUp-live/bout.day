package dsql

import (
	"context"
	"fmt"
	"net/url"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/dsql/auth"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Aurora DSQL closes connections after one hour and IAM tokens are minted per connection, so the pool recycles well before either. A Lambda instance serves one request
// at a time, so a few connections suffice, and short idle and health-check periods drop sockets that died while the
// sandbox was frozen instead of handing them to the next request.
const (
	maxConnLifetime   = 45 * time.Minute
	maxConnIdleTime   = 5 * time.Minute
	healthCheckPeriod = 30 * time.Second
	connectTimeout    = 5 * time.Second
	maxConns          = 4
)

// IAMPoolConfig authenticates every new connection with a freshly minted IAM token instead of a stored password; tokens
// expire within minutes, so minting per connection is what keeps long-lived Lambda pools able to reconnect.
// The "admin" user takes dsql:DbConnectAdmin; any other user takes dsql:DbConnect and needs a database role granted to its IAM role.
func IAMPoolConfig(endpoint, region, user string, creds aws.CredentialsProvider) (*pgxpool.Config, error) {
	dsn := (&url.URL{Scheme: "postgres", User: url.User(user), Host: endpoint + ":5432", Path: "/postgres", RawQuery: "sslmode=verify-full"}).String()
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, err
	}
	cfg.MaxConnLifetime = maxConnLifetime
	cfg.MaxConnIdleTime = maxConnIdleTime
	cfg.HealthCheckPeriod = healthCheckPeriod
	cfg.MaxConns = maxConns
	cfg.ConnConfig.ConnectTimeout = connectTimeout
	generate := auth.GenerateDbConnectAuthToken
	if user == "admin" {
		generate = auth.GenerateDBConnectAdminAuthToken
	}
	cfg.BeforeConnect = func(ctx context.Context, cc *pgx.ConnConfig) error {
		token, err := generate(ctx, endpoint, region, creds)
		if err != nil {
			return fmt.Errorf("dsql auth token: %w", err)
		}
		cc.Password = token
		return nil
	}
	return cfg, nil
}
