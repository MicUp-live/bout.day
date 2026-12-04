// Command migrate applies the embedded schema migrations to local PostgreSQL or Aurora DSQL and, for DSQL, grants
// the Lambda IAM roles their database role.
//
//	JAMLINE_DATABASE_URL=postgres://... migrate
//	DSQL_ENDPOINT=... AWS_REGION=... migrate -grant jamline_app=arn:aws:iam::123456789012:role/jamline-prod-api
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/jackc/pgx/v5/pgxpool"

	"jamline/internal/store/dsql"
)

type grants []string

func (g *grants) String() string     { return strings.Join(*g, ",") }
func (g *grants) Set(v string) error { *g = append(*g, v); return nil }

func main() {
	var grantFlags grants
	flag.Var(&grantFlags, "grant", "dbrole=iam-role-arn to grant after migrating (Aurora DSQL only; repeatable)")
	timeout := flag.Duration("timeout", 5*time.Minute, "overall deadline")
	flag.Parse()
	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()
	if err := run(ctx, grantFlags); err != nil {
		fmt.Fprintln(os.Stderr, "migrate:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, grantFlags grants) error {
	pool, dialect, err := connect(ctx)
	if err != nil {
		return err
	}
	defer pool.Close()
	if err := dsql.Migrate(ctx, pool, dialect); err != nil {
		return err
	}
	fmt.Println("migrations applied")
	if len(grantFlags) > 0 && dialect != dsql.AuroraDSQL {
		return errors.New("-grant applies only to Aurora DSQL (set DSQL_ENDPOINT)")
	}
	for _, g := range grantFlags {
		role, arn, ok := strings.Cut(g, "=")
		if !ok {
			return fmt.Errorf("-grant %q: want dbrole=iam-role-arn", g)
		}
		if err := dsql.GrantIAMRole(ctx, pool, role, arn); err != nil {
			return fmt.Errorf("grant %s: %w", role, err)
		}
		fmt.Printf("granted %s to %s\n", role, arn)
	}
	return nil
}

func connect(ctx context.Context) (*pgxpool.Pool, dsql.Dialect, error) {
	if url := os.Getenv("JAMLINE_DATABASE_URL"); url != "" {
		pool, err := pgxpool.New(ctx, url)
		return pool, dsql.Postgres, err
	}
	endpoint, region := os.Getenv("DSQL_ENDPOINT"), os.Getenv("AWS_REGION")
	if endpoint == "" || region == "" {
		return nil, 0, errors.New("set JAMLINE_DATABASE_URL for PostgreSQL, or DSQL_ENDPOINT and AWS_REGION for Aurora DSQL")
	}
	// Schema changes and IAM grants need the admin database role, which signs dsql:DbConnectAdmin tokens.
	cfg, err := dsql.IAMPoolConfig(endpoint, region, "admin", envCredentials)
	if err != nil {
		return nil, 0, err
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	return pool, dsql.AuroraDSQL, err
}

// envCredentials reads the standard AWS_* variables so the CLI needs no SDK config module; wrap it in aws-vault or
// `aws configure export-credentials --format env` to use a profile.
var envCredentials = aws.CredentialsProviderFunc(func(context.Context) (aws.Credentials, error) {
	creds := aws.Credentials{
		AccessKeyID: os.Getenv("AWS_ACCESS_KEY_ID"), SecretAccessKey: os.Getenv("AWS_SECRET_ACCESS_KEY"),
		SessionToken: os.Getenv("AWS_SESSION_TOKEN"), Source: "environment",
	}
	if creds.AccessKeyID == "" || creds.SecretAccessKey == "" {
		return aws.Credentials{}, errors.New("AWS_ACCESS_KEY_ID and AWS_SECRET_ACCESS_KEY are required for Aurora DSQL")
	}
	return creds, nil
})
