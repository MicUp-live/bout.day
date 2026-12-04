package dsql

import (
	"context"
	"embed"
	"fmt"
	"io/fs"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/*.sql
var migrations embed.FS

type Dialect int

const (
	AuroraDSQL Dialect = iota
	Postgres
)

// Migrate applies every migration in its own implicit transaction because Aurora DSQL rejects multi-statement and mixed DDL transactions; each file is idempotent, so reruns are safe.
func Migrate(ctx context.Context, pool *pgxpool.Pool, dialect Dialect) error {
	names, err := fs.Glob(migrations, "migrations/*.sql")
	if err != nil {
		return err
	}
	slices.Sort(names)
	for _, name := range names {
		sql, err := migrations.ReadFile(name)
		if err != nil {
			return err
		}
		stmt := string(sql)
		if dialect == Postgres {
			// PostgreSQL 16 has no ASYNC index builds; the synchronous form is equivalent on an empty local database.
			stmt = strings.Replace(stmt, " INDEX ASYNC ", " INDEX ", 1)
		}
		if _, err := pool.Exec(ctx, stmt); err != nil {
			return fmt.Errorf("migration %s: %w", name, err)
		}
	}
	return nil
}
