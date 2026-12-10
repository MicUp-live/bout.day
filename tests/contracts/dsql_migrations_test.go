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
	"testing/fstest"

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
		sharedPoolErr = dsql.Migrate(context.Background(), sharedPool, dsql.Postgres, localMigrations(t))
	})
	if sharedPoolErr != nil {
		t.Fatalf("local PostgreSQL 16 unavailable (mise run db:up): %v", sharedPoolErr)
	}
	return sharedPool
}

// localMigrations is what mise-tasks/db/migrate hands cmd/migrate on PostgreSQL: the canonical files with ASYNC removed.
func localMigrations(t *testing.T) fstest.MapFS {
	t.Helper()
	files, err := filepath.Glob("../../internal/store/dsql/migrations/*.sql")
	must(t, err)
	out := fstest.MapFS{}
	for _, f := range files {
		raw, err := os.ReadFile(f)
		must(t, err)
		out[filepath.Base(f)] = &fstest.MapFile{Data: []byte(strings.ReplaceAll(string(raw), " INDEX ASYNC ", " INDEX "))}
	}
	return out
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
	must(t, dsql.Migrate(ctx, pool, dsql.Postgres, localMigrations(t)))
	files, err := filepath.Glob("../../internal/store/dsql/migrations/*.sql")
	must(t, err)
	var applied int
	must(t, pool.QueryRow(ctx, `SELECT COUNT(*) FROM schema_migrations`).Scan(&applied))
	if applied != len(files) {
		t.Fatalf("schema_migrations should record all %d migrations, got %d", len(files), applied)
	}

	bout := "bout-" + randomID()
	_, err = pool.Exec(ctx, `INSERT INTO idempotency_keys (bout_id, idempotency_key, request_hash, response_json) VALUES ($1, 'sbo:k1', 'h', '{}')`, bout)
	must(t, err)
	must(t, dsql.Migrate(ctx, pool, dsql.Postgres, localMigrations(t)))
	var kept int
	must(t, pool.QueryRow(ctx, `SELECT COUNT(*) FROM idempotency_keys WHERE bout_id = $1`, bout).Scan(&kept))
	if kept != 1 {
		t.Fatalf("rerunning migrations must keep live idempotency keys, got %d rows", kept)
	}

	var checksum string
	must(t, pool.QueryRow(ctx, `SELECT checksum FROM schema_migrations WHERE version = '0001_users'`).Scan(&checksum))
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `UPDATE schema_migrations SET checksum = $1 WHERE version = '0001_users'`, checksum)
	})
	_, err = pool.Exec(ctx, `UPDATE schema_migrations SET checksum = 'edited' WHERE version = '0001_users'`)
	must(t, err)
	if err := dsql.Migrate(ctx, pool, dsql.Postgres, localMigrations(t)); !errors.Is(err, dsql.ErrMigrationChanged) {
		t.Fatalf("an applied migration whose file changed must stop the run, got %v", err)
	}
}

// Story: the Go migrator never rewrites SQL. Handed the canonical DSQL files, PostgreSQL refuses the first ASYNC index
// with a pointer to mise run db:migrate, which is the one place ASYNC is stripped for local databases.
func TestMigratorLeavesAsyncStrippingToTheMiseTask(t *testing.T) {
	pool := backendPool(t)
	ctx := context.Background()
	canonical := fstest.MapFS{"9999_probe.sql": {Data: []byte("CREATE INDEX ASYNC IF NOT EXISTS idx_probe ON users (created_at)")}}
	if err := dsql.Migrate(ctx, pool, dsql.Postgres, canonical); !errors.Is(err, dsql.ErrAsyncOnPostgres) {
		t.Fatalf("an ASYNC index on PostgreSQL must be refused, got %v", err)
	}
	task, err := os.ReadFile("../../mise-tasks/db/migrate")
	must(t, err)
	if !strings.Contains(string(task), "INDEX ASYNC") {
		t.Fatal("mise-tasks/db/migrate must strip ASYNC for local PostgreSQL")
	}
}

// Story: the schema is the guide's owner-scoped, bout-partitioned DDL: no league tables, every live table keyed by bout_id,
// and the event log keyed by (bout_id, created_at_ms, event_id) so writers never contend on a sequence counter.
func TestSchemaMatchesTheOwnerScopedBoutPartitionedDDL(t *testing.T) {
	pool := backendPool(t)
	ctx := context.Background()
	want := []string{"users", "teams", "skaters", "bouts", "bout_teams", "jams", "jam_teams", "bout_clocks", "bout_clock_snapshots",
		"bout_role_leases", "bout_role_locks", "scoring_trips", "fieldings", "penalties", "timeouts", "box_trips", "idempotency_keys",
		"bout_events", "sponsors", "bout_sponsors", "statsbook_exports", "bout_coach_plans", "bout_co_hnsos",
		"user_passkeys", "webauthn_challenges", "user_recovery_codes", "user_keybindings"}
	for _, table := range want {
		var n int
		must(t, pool.QueryRow(ctx, `SELECT COUNT(*) FROM information_schema.tables WHERE table_schema = 'public' AND table_name = $1`, table).Scan(&n))
		if n != 1 {
			t.Fatalf("table %s is missing", table)
		}
	}
	for _, gone := range []string{"leagues", "league_admins", "webauthn_credentials", "admins"} {
		var n int
		must(t, pool.QueryRow(ctx, `SELECT COUNT(*) FROM information_schema.tables WHERE table_schema = 'public' AND table_name = $1`, gone).Scan(&n))
		if n != 0 {
			t.Fatalf("table %s must not exist; JamLine has no leagues or admin accounts", gone)
		}
	}
	rows, err := pool.Query(ctx, `SELECT a.attname FROM pg_index i JOIN pg_attribute a ON a.attrelid = i.indrelid AND a.attnum = ANY(i.indkey)
		WHERE i.indrelid = 'bout_events'::regclass AND i.indisprimary ORDER BY array_position(i.indkey, a.attnum)`)
	must(t, err)
	var pk []string
	for rows.Next() {
		var col string
		must(t, rows.Scan(&col))
		pk = append(pk, col)
	}
	if strings.Join(pk, ",") != "bout_id,created_at_ms,event_id" {
		t.Fatalf("bout_events primary key = %v, want (bout_id, created_at_ms, event_id)", pk)
	}
	for _, table := range []string{"bouts", "teams", "sponsors"} {
		var n int
		must(t, pool.QueryRow(ctx, `SELECT COUNT(*) FROM information_schema.columns WHERE table_name = $1 AND column_name = 'owner_id'`, table).Scan(&n))
		if n != 1 {
			t.Fatalf("%s must be owner-scoped by owner_id", table)
		}
	}
}
