package contracts

import (
	"context"
	"os"
	"path/filepath"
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
		t.Skip("JAMLINE_DATABASE_URL is unset; run via mise run test:contracts after mise run db:up")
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

// Story: an operator reruns migrations against Aurora DSQL; every file is one idempotent statement, as DSQL requires.
func TestMigrationsAreSingleStatementAndRerunnable(t *testing.T) {
	files, err := filepath.Glob("../../internal/store/dsql/migrations/*.sql")
	must(t, err)
	if len(files) == 0 {
		t.Fatal("no migrations found")
	}
	for _, f := range files {
		raw, err := os.ReadFile(f)
		must(t, err)
		sql := strings.TrimSpace(string(raw))
		// IF NOT EXISTS covers CREATE; IF EXISTS covers DROP COLUMN on already-created databases.
		idempotent := strings.Contains(sql, "IF NOT EXISTS") || strings.Contains(sql, "IF EXISTS")
		if strings.Count(strings.TrimSuffix(sql, ";"), ";") != 0 || !idempotent {
			t.Fatalf("%s must hold exactly one idempotent statement", filepath.Base(f))
		}
	}
	pool := backendPool(t)
	must(t, dsql.Migrate(context.Background(), pool, dsql.Postgres))
	must(t, dsql.Migrate(context.Background(), pool, dsql.Postgres))
}
