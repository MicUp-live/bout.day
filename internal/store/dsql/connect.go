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

// Aurora DSQL closes connections after one hour, so the pool recycles them first.
const maxConnLifetime = 55 * time.Minute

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
