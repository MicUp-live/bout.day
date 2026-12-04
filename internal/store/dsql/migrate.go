package dsql

import (
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/*.sql
var embedded embed.FS

// Migrations is the canonical Aurora DSQL schema, one statement per file. Local PostgreSQL runs a copy with ASYNC
// stripped, which mise run db:migrate prepares; the migrator itself never rewrites SQL.
func Migrations() fs.FS {
	sub, err := fs.Sub(embedded, "migrations")
	if err != nil {
		panic(err)
	}
	return sub
}

var ErrAsyncOnPostgres = errors.New("PostgreSQL cannot run CREATE INDEX ASYNC; apply local migrations with mise run db:migrate")

type Dialect int

const (
	AuroraDSQL Dialect = iota
	Postgres
)

var ErrMigrationChanged = errors.New("an applied migration file was edited; add a new migration instead")

// Migrate applies each pending *.sql file of files in its own implicit transaction because Aurora DSQL rejects
// multi-statement and mixed DDL/DML transactions, then records it in schema_migrations in a second transaction. Every file
// stays idempotent, so a crash between the two, or a concurrent migrator, only reruns harmless DDL.
func Migrate(ctx context.Context, pool *pgxpool.Pool, dialect Dialect, files fs.FS) error {
	if _, err := pool.Exec(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
		version TEXT PRIMARY KEY,
		checksum TEXT NOT NULL,
		applied_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
	)`); err != nil {
		return fmt.Errorf("schema_migrations: %w", err)
	}
	names, err := fs.Glob(files, "*.sql")
	if err != nil {
		return err
	}
	slices.Sort(names)
	for _, name := range names {
		raw, err := fs.ReadFile(files, name)
		if err != nil {
			return err
		}
		version := strings.TrimSuffix(path.Base(name), ".sql")
		sum := sha256.Sum256(raw)
		checksum := hex.EncodeToString(sum[:])
		var applied string
		err = pool.QueryRow(ctx, `SELECT checksum FROM schema_migrations WHERE version = $1`, version).Scan(&applied)
		switch {
		case err == nil && applied == checksum:
			continue
		case err == nil:
			return fmt.Errorf("migration %s: %w", version, ErrMigrationChanged)
		case !errors.Is(err, pgx.ErrNoRows):
			return fmt.Errorf("migration %s: %w", version, err)
		}
		stmt := string(raw)
		if dialect == Postgres && strings.Contains(stmt, " INDEX ASYNC ") {
			return fmt.Errorf("migration %s: %w", version, ErrAsyncOnPostgres)
		}
		if err := execDDL(ctx, pool, dialect, stmt); err != nil {
			return fmt.Errorf("migration %s: %w", version, err)
		}
		if _, err := pool.Exec(ctx, `INSERT INTO schema_migrations (version, checksum) VALUES ($1, $2) ON CONFLICT (version) DO NOTHING`,
			version, checksum); err != nil {
			return fmt.Errorf("record migration %s: %w", version, err)
		}
	}
	return nil
}

// execDDL waits for DSQL's asynchronous index builds so a later migration or the first request never sees a half-built
// unique index. CREATE INDEX ASYNC returns the job id; IF NOT EXISTS on an existing index returns no row and needs no wait.
func execDDL(ctx context.Context, pool *pgxpool.Pool, dialect Dialect, stmt string) error {
	if dialect != AuroraDSQL || !strings.Contains(stmt, " INDEX ASYNC ") {
		_, err := pool.Exec(ctx, stmt)
		return err
	}
	var jobID string
	err := pool.QueryRow(ctx, stmt).Scan(&jobID)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && jobID == "" {
		return nil
	}
	if err != nil {
		return err
	}
	_, err = pool.Exec(ctx, `CALL sys.wait_for_job($1)`, jobID)
	return err
}

var dbRoleName = regexp.MustCompile(`^[a-z_][a-z0-9_]{0,62}$`)
var iamRoleARN = regexp.MustCompile(`^arn:aws[a-z-]*:iam::[0-9]{12}:role/[A-Za-z0-9+=,.@_/-]{1,512}$`)

var ErrInvalidGrant = errors.New("grant needs a lowercase database role name and an IAM role ARN")

// GrantIAMRole lets a Lambda IAM role connect with dsql:DbConnect as dbRole. Run it as admin after every Migrate because
// GRANT ... ON ALL TABLES only covers tables that already exist. Each statement is its own transaction, as DSQL requires.
func GrantIAMRole(ctx context.Context, pool *pgxpool.Pool, dbRole, roleARN string) error {
	if !dbRoleName.MatchString(dbRole) || dbRole == "admin" || !iamRoleARN.MatchString(roleARN) {
		return ErrInvalidGrant
	}
	ident := pgx.Identifier{dbRole}.Sanitize()
	var exists bool
	if err := pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = $1)`, dbRole).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		if _, err := pool.Exec(ctx, `CREATE ROLE `+ident+` WITH LOGIN`); err != nil {
			return fmt.Errorf("create role: %w", err)
		}
	}
	var mapped bool
	if err := pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM sys.iam_pg_role_mappings WHERE pg_role_name = $1 AND arn = $2)`,
		dbRole, roleARN).Scan(&mapped); err != nil {
		return fmt.Errorf("read iam role mappings: %w", err)
	}
	if !mapped {
		if _, err := pool.Exec(ctx, `AWS IAM GRANT `+ident+` TO '`+roleARN+`'`); err != nil {
			return fmt.Errorf("aws iam grant: %w", err)
		}
	}
	for _, stmt := range []string{
		`GRANT USAGE ON SCHEMA public TO ` + ident,
		`GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO ` + ident,
	} {
		if _, err := pool.Exec(ctx, stmt); err != nil {
			return fmt.Errorf("grant: %w", err)
		}
	}
	return nil
}
