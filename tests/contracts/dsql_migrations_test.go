package contracts

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"jamline/internal/store/dsql"
)

var (
	sharedPool    *pgxpool.Pool
	sharedPoolErr error
	sharedOnce    sync.Once
)

// The PostgreSQL 16 stand-in for Aurora DSQL is shared across tests; every test writes under fresh random bout ids so runs never collide.
func backendPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	url := os.Getenv("JAMLINE_DATABASE_URL")
	if url == "" {
		if os.Getenv("JAMLINE_SKIP_DB_TESTS") == "1" {
			t.Skip("JAMLINE_SKIP_DB_TESTS=1 opted out of database contract tests")
		}
		t.Fatal("JAMLINE_DATABASE_URL is unset; run mise run db:up, or set JAMLINE_SKIP_DB_TESTS=1 to opt out explicitly")
	}
	sharedOnce.Do(func() {
		cfg, err := pgxpool.ParseConfig(url)
		if err != nil {
			sharedPoolErr = err
			return
		}
		cfg.MaxConns = 48
		sharedPool, err = pgxpool.NewWithConfig(context.Background(), cfg)
		if err != nil {
			sharedPoolErr = err
			return
		}
		sharedPoolErr = dsql.Migrate(context.Background(), sharedPool, dsql.Postgres)
	})
	if sharedPoolErr != nil {
		t.Fatalf("local PostgreSQL 16 unavailable (mise run db:up): %v", sharedPoolErr)
	}
	return sharedPool
}

var (
	createTable    = regexp.MustCompile(`^CREATE TABLE IF NOT EXISTS (\w+) \(`)
	createIndex    = regexp.MustCompile(`^CREATE (UNIQUE )?INDEX ASYNC IF NOT EXISTS \w+ ON (\w+) \(`)
	addColumn      = regexp.MustCompile(`^ALTER TABLE (\w+) ADD COLUMN IF NOT EXISTS \w+ [A-Z]+$`)
	dropColumn     = regexp.MustCompile(`^ALTER TABLE (\w+) DROP COLUMN IF EXISTS \w+$`)
	dropTable      = regexp.MustCompile(`^DROP TABLE IF EXISTS (\w+)$`)
	sqlLineComment = regexp.MustCompile(`(?m)^\s*--.*$`)
)

// Story: an operator reruns migrations against Aurora DSQL; every file is one idempotent statement DSQL accepts, and no file
// drops a table that a later migration recreates, because the rerun would wipe live rows.
func TestMigrationsAreSingleIdempotentDSQLStatements(t *testing.T) {
	files, err := filepath.Glob("../../internal/store/dsql/migrations/*.sql")
	must(t, err)
	if len(files) == 0 {
		t.Fatal("no migrations found")
	}
	dropped := map[string]string{}
	for _, f := range files {
		raw, err := os.ReadFile(f)
		must(t, err)
		name := filepath.Base(f)
		stmt := strings.TrimSuffix(strings.TrimSpace(sqlLineComment.ReplaceAllString(string(raw), "")), ";")
		if strings.Contains(stmt, ";") || strings.Contains(stmt, "/*") {
			t.Fatalf("%s must hold exactly one statement and only -- comments", name)
		}
		switch {
		case createTable.MatchString(stmt):
			if by, ok := dropped[createTable.FindStringSubmatch(stmt)[1]]; ok {
				t.Fatalf("%s recreates a table %s dropped; reruns would wipe it", name, by)
			}
		case createIndex.MatchString(stmt), dropColumn.MatchString(stmt):
		case addColumn.MatchString(stmt):
			// DSQL refuses ADD COLUMN with NOT NULL, DEFAULT, or any other constraint.
		case dropTable.MatchString(stmt):
			dropped[dropTable.FindStringSubmatch(stmt)[1]] = name
		default:
			t.Fatalf("%s is not an idempotent CREATE TABLE, CREATE INDEX ASYNC, ADD/DROP COLUMN, or DROP TABLE: %q", name, stmt)
		}
	}
}

// Story: the operator migrates twice in a row mid-season; the second run applies nothing, live idempotency keys survive,
// and an edited, already-applied migration is refused instead of silently skipped.
func TestMigrateTracksAppliedVersionsAndKeepsLiveRows(t *testing.T) {
	pool := backendPool(t)
	ctx := context.Background()
	must(t, dsql.Migrate(ctx, pool, dsql.Postgres))
	files, err := filepath.Glob("../../internal/store/dsql/migrations/*.sql")
	must(t, err)
	var applied int
	must(t, pool.QueryRow(ctx, `SELECT COUNT(*) FROM schema_migrations`).Scan(&applied))
	if applied != len(files) {
		t.Fatalf("schema_migrations should record all %d migrations, got %d", len(files), applied)
	}

	bout := "bout-" + randomID()
	_, err = pool.Exec(ctx, `INSERT INTO command_idempotency_keys (bout_id, actor_role, idempotency_key, request_hash, seq, response_json, expires_at)
		VALUES ($1, 'sbo', 'k1', 'h', 1, '{}', NOW() + INTERVAL '1 day')`, bout)
	must(t, err)
	must(t, dsql.Migrate(ctx, pool, dsql.Postgres))
	var kept int
	must(t, pool.QueryRow(ctx, `SELECT COUNT(*) FROM command_idempotency_keys WHERE bout_id = $1`, bout).Scan(&kept))
	if kept != 1 {
		t.Fatalf("rerunning migrations must keep live idempotency keys, got %d rows", kept)
	}

	var checksum string
	must(t, pool.QueryRow(ctx, `SELECT checksum FROM schema_migrations WHERE version = '0001_bouts'`).Scan(&checksum))
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `UPDATE schema_migrations SET checksum = $1 WHERE version = '0001_bouts'`, checksum)
	})
	_, err = pool.Exec(ctx, `UPDATE schema_migrations SET checksum = 'edited' WHERE version = '0001_bouts'`)
	must(t, err)
	if err := dsql.Migrate(ctx, pool, dsql.Postgres); !errors.Is(err, dsql.ErrMigrationChanged) {
		t.Fatalf("an applied migration whose file changed must stop the run, got %v", err)
	}
}
