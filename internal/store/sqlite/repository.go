// Package sqlite implements store.Repository on an embedded pure-Go SQLite database for offline cmd/local operation.
package sqlite

import (
	"context"
	"database/sql"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	// register database/sql "sqlite" driver
	_ "modernc.org/sqlite"

	"jamline/internal/store"
)

//go:embed schema.sql
var schemaSQL string

// fixedTimeLayout pads nanoseconds to 9 digits so UTC timestamps compare identically in SQLite TEXT ordering and time.Time.
const fixedTimeLayout = "2006-01-02T15:04:05.000000000Z"

func formatTime(t time.Time) string {
	return t.UTC().Format(fixedTimeLayout)
}

func nowStr() string {
	return formatTime(time.Now())
}

func parseTime(s string) (time.Time, error) {
	if s == "" {
		return time.Time{}, nil
	}
	return time.Parse(time.RFC3339Nano, s)
}

type Repository struct {
	db *sql.DB
}

// Open opens (or creates) a SQLite database at path, applies the embedded schema, and configures single-writer
// serialization so every WithTx call provides the same lease fencing as PostgreSQL FOR UPDATE without SQLITE_BUSY races.
func Open(ctx context.Context, path string) (*Repository, error) {
	if path != ":memory:" && !strings.HasPrefix(path, "file:") {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return nil, fmt.Errorf("create sqlite directory: %w", err)
		}
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	// Single connection serializes transactions in-process, avoiding SQLITE_BUSY and giving FOR UPDATE semantics.
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("ping sqlite: %w", err)
	}
	for _, pragma := range []string{
		"PRAGMA journal_mode=WAL;",
		"PRAGMA synchronous=NORMAL;",
		"PRAGMA busy_timeout=5000;",
	} {
		if _, err := db.ExecContext(ctx, pragma); err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("sqlite %s: %w", pragma, err)
		}
	}
	if err := applySchema(ctx, db); err != nil {
		_ = db.Close()
		return nil, err
	}
	return &Repository{db: db}, nil
}

const currentSchemaVersion = 5

// applySchema tracks schema evolution via PRAGMA user_version while safely upgrading existing unversioned jamline.db files.
func applySchema(ctx context.Context, db *sql.DB) error {
	var version int
	if err := db.QueryRowContext(ctx, "PRAGMA user_version;").Scan(&version); err != nil {
		return fmt.Errorf("read sqlite schema version: %w", err)
	}
	if version > currentSchemaVersion {
		return fmt.Errorf("sqlite schema version %d is newer than supported version %d", version, currentSchemaVersion)
	}
	if version < currentSchemaVersion {
		if version == 3 {
			if _, err := db.ExecContext(ctx, "DROP TABLE IF EXISTS user_statsbook_templates;"); err != nil {
				return fmt.Errorf("migrate user_statsbook_templates: %w", err)
			}
		}
		if _, err := db.ExecContext(ctx, schemaSQL); err != nil {
			return fmt.Errorf("apply sqlite schema: %w", err)
		}
		if _, err := db.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d;", currentSchemaVersion)); err != nil {
			return fmt.Errorf("set sqlite schema version: %w", err)
		}
	}
	return nil
}

func (r *Repository) Close() error {
	return r.db.Close()
}

func (r *Repository) WithTx(ctx context.Context, fn func(context.Context, store.Tx) error) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := fn(ctx, txn{tx}); err != nil {
		return err
	}
	return tx.Commit()
}

type txn struct {
	tx *sql.Tx
}

type scanner interface {
	Scan(dest ...any) error
}

func notFound(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return store.ErrNotFound
	}
	return err
}

func collect[T any](rows *sql.Rows, err error, scan func(scanner) (T, error)) ([]T, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []T
	for rows.Next() {
		v, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func (t txn) exec(ctx context.Context, query string, args ...any) error {
	_, err := t.tx.ExecContext(ctx, query, args...)
	return err
}

func (t txn) InsertUser(ctx context.Context, u store.User) error {
	return t.exec(ctx, `INSERT INTO users (user_id, email, password_hash, created_at) VALUES (?, ?, ?, ?)`,
		u.ID, u.Email, u.PasswordHash, nowStr())
}

func scanUser(row scanner) (store.User, error) {
	var u store.User
	return u, notFound(row.Scan(&u.ID, &u.Email, &u.PasswordHash))
}

func (t txn) UserByEmail(ctx context.Context, email string) (store.User, error) {
	return scanUser(t.tx.QueryRowContext(ctx, `SELECT user_id, email, password_hash FROM users WHERE email = ?`, email))
}

func (t txn) UserByID(ctx context.Context, id string) (store.User, error) {
	return scanUser(t.tx.QueryRowContext(ctx, `SELECT user_id, email, password_hash FROM users WHERE user_id = ?`, id))
}

func scanTeam(row scanner) (store.Team, error) {
	var tm store.Team
	return tm, notFound(row.Scan(&tm.ID, &tm.OwnerID, &tm.Name, &tm.ColorHex))
}

func (t txn) InsertTeam(ctx context.Context, tm store.Team) error {
	return t.exec(ctx, `INSERT INTO teams (team_id, owner_id, name, color_hex) VALUES (?, ?, ?, ?)`,
		tm.ID, tm.OwnerID, tm.Name, tm.ColorHex)
}

func (t txn) Team(ctx context.Context, teamID string) (store.Team, error) {
	return scanTeam(t.tx.QueryRowContext(ctx, `SELECT team_id, owner_id, name, color_hex FROM teams WHERE team_id = ?`, teamID))
}

func (t txn) TeamsByOwner(ctx context.Context, ownerID string) ([]store.Team, error) {
	rows, err := t.tx.QueryContext(ctx, `SELECT team_id, owner_id, name, color_hex FROM teams WHERE owner_id = ? ORDER BY name, team_id`, ownerID)
	return collect(rows, err, scanTeam)
}

func (t txn) UpdateTeam(ctx context.Context, ownerID, teamID, name, colorHex string) error {
	return t.exec(ctx, `UPDATE teams SET name = ?, color_hex = ? WHERE owner_id = ? AND team_id = ?`, name, colorHex, ownerID, teamID)
}

func (t txn) TeamInUseByBout(ctx context.Context, ownerID, teamID string) (bool, error) {
	var inUse int
	err := t.tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM bouts WHERE owner_id = ? AND (home_team_id = ? OR away_team_id = ?))`, ownerID, teamID, teamID).Scan(&inUse)
	return inUse != 0, err
}

func (t txn) DeleteTeam(ctx context.Context, ownerID, teamID string) error {
	if err := t.exec(ctx, `DELETE FROM skaters WHERE team_id = ?`, teamID); err != nil {
		return err
	}
	return t.exec(ctx, `DELETE FROM teams WHERE owner_id = ? AND team_id = ?`, ownerID, teamID)
}

func (t txn) ReplaceSkaters(ctx context.Context, teamID string, skaters []store.Skater) error {
	if err := t.exec(ctx, `DELETE FROM skaters WHERE team_id = ?`, teamID); err != nil {
		return err
	}
	for _, s := range skaters {
		if err := t.exec(ctx, `INSERT INTO skaters (skater_id, team_id, number, name) VALUES (?, ?, ?, ?)`,
			s.ID, teamID, s.Number, s.Name); err != nil {
			return err
		}
	}
	return nil
}

func (t txn) Skaters(ctx context.Context, teamID string) ([]store.Skater, error) {
	rows, err := t.tx.QueryContext(ctx, `SELECT skater_id, team_id, number, name FROM skaters WHERE team_id = ? ORDER BY number, skater_id`, teamID)
	return collect(rows, err, func(row scanner) (store.Skater, error) {
		var s store.Skater
		return s, row.Scan(&s.ID, &s.TeamID, &s.Number, &s.Name)
	})
}

func (t txn) SkatersByOwner(ctx context.Context, ownerID string) ([]store.Skater, error) {
	rows, err := t.tx.QueryContext(ctx, `SELECT s.skater_id, s.team_id, s.number, s.name FROM skaters s JOIN teams t ON t.team_id = s.team_id
		WHERE t.owner_id = ? ORDER BY s.team_id, s.number, s.skater_id`, ownerID)
	return collect(rows, err, func(row scanner) (store.Skater, error) {
		var s store.Skater
		return s, row.Scan(&s.ID, &s.TeamID, &s.Number, &s.Name)
	})
}

const boutColumns = `bout_id, short_code, join_pin, owner_id, home_team_id, away_team_id, title, venue,
	COALESCE(event_date, ''), sanctioning_body, ruleset_id, ruleset_json, status, created_at`

func scanBout(row scanner) (store.Bout, error) {
	var b store.Bout
	var createdStr string
	err := row.Scan(&b.ID, &b.ShortCode, &b.JoinPIN, &b.OwnerID, &b.HomeTeamID, &b.AwayTeamID, &b.Title, &b.Venue, &b.EventDate,
		&b.SanctioningBody, &b.RulesetID, &b.RulesetJSON, &b.Status, &createdStr)
	if err != nil {
		return b, notFound(err)
	}
	b.CreatedAt, err = parseTime(createdStr)
	return b, err
}

func (t txn) InsertBout(ctx context.Context, b store.Bout) error {
	err := t.exec(ctx, `INSERT INTO bouts (bout_id, short_code, join_pin, owner_id, home_team_id, away_team_id, title, venue, event_date,
		sanctioning_body, ruleset_id, ruleset_json, status, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, NULLIF(?, ''), ?, ?, ?, ?, ?)`,
		b.ID, b.ShortCode, b.JoinPIN, b.OwnerID, b.HomeTeamID, b.AwayTeamID, b.Title, b.Venue, b.EventDate, b.SanctioningBody,
		b.RulesetID, b.RulesetJSON, b.Status, nowStr())
	if err != nil && strings.Contains(err.Error(), "bouts.short_code") {
		return fmt.Errorf("%w: %w", store.ErrDuplicateShortCode, err)
	}
	return err
}

func (t txn) Bout(ctx context.Context, boutID string) (store.Bout, error) {
	return scanBout(t.tx.QueryRowContext(ctx, `SELECT `+boutColumns+` FROM bouts WHERE bout_id = ?`, boutID))
}

func (t txn) BoutByShortCode(ctx context.Context, shortCode string) (store.Bout, error) {
	return scanBout(t.tx.QueryRowContext(ctx, `SELECT `+boutColumns+` FROM bouts WHERE short_code = ?`, shortCode))
}

func (t txn) BoutsByOwner(ctx context.Context, ownerID string) ([]store.Bout, error) {
	rows, err := t.tx.QueryContext(ctx, `SELECT `+boutColumns+` FROM bouts WHERE owner_id = ? ORDER BY created_at DESC, bout_id LIMIT 200`, ownerID)
	return collect(rows, err, scanBout)
}

func (t txn) UpdateBout(ctx context.Context, boutID, title, venue, eventDate, sanctioningBody string) error {
	return t.exec(ctx, `UPDATE bouts SET title = ?, venue = ?, event_date = NULLIF(?, ''), sanctioning_body = ? WHERE bout_id = ?`,
		title, venue, eventDate, sanctioningBody, boutID)
}

func (t txn) UpdateBoutRuleset(ctx context.Context, boutID, rulesetID, rulesetJSON string) error {
	return t.exec(ctx, `UPDATE bouts SET ruleset_id = ?, ruleset_json = ? WHERE bout_id = ?`, rulesetID, rulesetJSON, boutID)
}

var boutTables = []string{
	"bout_teams", "jams", "jam_teams", "bout_clocks", "bout_clock_snapshots",
	"bout_role_leases", "bout_role_locks", "scoring_trips", "fieldings",
	"penalties", "timeouts", "box_trips", "idempotency_keys", "bout_events",
	"bout_sponsors", "statsbook_exports", "bout_coach_plans", "bout_co_hnsos",
	"bouts",
}

func (t txn) DeleteBout(ctx context.Context, boutID string) error {
	for _, table := range boutTables {
		if err := t.exec(ctx, `DELETE FROM `+table+` WHERE bout_id = ?`, boutID); err != nil {
			return err
		}
	}
	return nil
}

func (t txn) MarkBoutDeleting(ctx context.Context, boutID string) error {
	return t.exec(ctx, `UPDATE bouts SET status = ? WHERE bout_id = ?`, store.BoutDeleting, boutID)
}

func (t txn) DeleteBoutEventsBatch(ctx context.Context, boutID string, limit int) (int64, error) {
	res, err := t.tx.ExecContext(ctx, `DELETE FROM bout_events WHERE rowid IN (SELECT rowid FROM bout_events WHERE bout_id = ? LIMIT ?)`, boutID, limit)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func (t txn) DeleteBoutIdempotencyBatch(ctx context.Context, boutID string, limit int) (int64, error) {
	res, err := t.tx.ExecContext(ctx, `DELETE FROM idempotency_keys WHERE rowid IN (SELECT rowid FROM idempotency_keys WHERE bout_id = ? LIMIT ?)`, boutID, limit)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func (t txn) LockBoutStatus(ctx context.Context, boutID string) (store.Bout, error) {
	return t.Bout(ctx, boutID)
}

func (t txn) UpdateBoutSummary(ctx context.Context, boutID string, s store.BoutSummary) error {
	return t.exec(ctx, `UPDATE bouts SET status = ?, current_period = ?, current_jam = ?, in_jam = ?, in_overtime = ?, in_sudden_score = ?
		WHERE bout_id = ?`, s.Status, s.CurrentPeriod, s.CurrentJam, s.InJam, s.InOvertime, s.InSuddenScore, boutID)
}

func (t txn) SetJoinPIN(ctx context.Context, boutID, pin string) error {
	return t.exec(ctx, `UPDATE bouts SET join_pin = ? WHERE bout_id = ?`, pin, boutID)
}

func (t txn) InsertBoutTeam(ctx context.Context, boutID string, bt store.BoutTeam) error {
	return t.exec(ctx, `INSERT INTO bout_teams (bout_id, team_id, side, timeouts_left, reviews_left) VALUES (?, ?, ?, ?, ?)`,
		boutID, bt.TeamID, bt.Side, bt.TimeoutsLeft, bt.ReviewsLeft)
}

func (t txn) UpdateBoutTeam(ctx context.Context, boutID string, bt store.BoutTeam) error {
	return t.exec(ctx, `UPDATE bout_teams SET timeouts_left = ?, reviews_left = ? WHERE bout_id = ? AND team_id = ?`,
		bt.TimeoutsLeft, bt.ReviewsLeft, boutID, bt.TeamID)
}

func (t txn) BoutTeams(ctx context.Context, boutID string) ([]store.BoutTeam, error) {
	rows, err := t.tx.QueryContext(ctx, `SELECT team_id, side, timeouts_left, reviews_left FROM bout_teams WHERE bout_id = ? ORDER BY side DESC`, boutID)
	return collect(rows, err, func(row scanner) (store.BoutTeam, error) {
		var bt store.BoutTeam
		return bt, row.Scan(&bt.TeamID, &bt.Side, &bt.TimeoutsLeft, &bt.ReviewsLeft)
	})
}

func scanLease(row scanner) (store.RoleLease, error) {
	var l store.RoleLease
	return l, notFound(row.Scan(&l.Role, &l.ActiveDeviceID, &l.LeaseEpoch))
}

func (t txn) InsertRoleLease(ctx context.Context, boutID string, l store.RoleLease) error {
	return t.exec(ctx, `INSERT INTO bout_role_leases (bout_id, role, active_device_id, lease_epoch) VALUES (?, ?, NULLIF(?, ''), ?)`,
		boutID, l.Role, l.ActiveDeviceID, l.LeaseEpoch)
}

func (t txn) RoleLeaseForUpdate(ctx context.Context, boutID, role string) (store.RoleLease, error) {
	return scanLease(t.tx.QueryRowContext(ctx, `SELECT role, COALESCE(active_device_id, ''), lease_epoch FROM bout_role_leases
		WHERE bout_id = ? AND role = ?`, boutID, role))
}

func (t txn) RoleLeases(ctx context.Context, boutID string) ([]store.RoleLease, error) {
	rows, err := t.tx.QueryContext(ctx, `SELECT role, COALESCE(active_device_id, ''), lease_epoch FROM bout_role_leases WHERE bout_id = ? ORDER BY role`, boutID)
	return collect(rows, err, scanLease)
}

func (t txn) UpdateRoleLease(ctx context.Context, boutID string, l store.RoleLease) error {
	return t.exec(ctx, `UPDATE bout_role_leases SET active_device_id = NULLIF(?, ''), lease_epoch = ? WHERE bout_id = ? AND role = ?`,
		l.ActiveDeviceID, l.LeaseEpoch, boutID, l.Role)
}

func (t txn) BumpAllRoleLeases(ctx context.Context, boutID string) error {
	return t.exec(ctx, `UPDATE bout_role_leases SET lease_epoch = lease_epoch + 1 WHERE bout_id = ?`, boutID)
}

const roleLockColumns = `bout_id, request_id, claim_secret_hash, role, device_id, official_name, status, lease_epoch, updated_at`

func scanRoleLock(row scanner) (store.RoleLock, error) {
	var l store.RoleLock
	var updatedStr string
	err := row.Scan(&l.BoutID, &l.RequestID, &l.ClaimSecretHash, &l.Role, &l.DeviceID, &l.OfficialName, &l.Status, &l.LeaseEpoch, &updatedStr)
	if err != nil {
		return l, notFound(err)
	}
	l.UpdatedAt, err = parseTime(updatedStr)
	return l, err
}

func (t txn) InsertRoleLock(ctx context.Context, l store.RoleLock) error {
	return t.exec(ctx, `INSERT INTO bout_role_locks (bout_id, request_id, claim_secret_hash, role, device_id, official_name, status, lease_epoch, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		l.BoutID, l.RequestID, l.ClaimSecretHash, l.Role, l.DeviceID, l.OfficialName, l.Status, l.LeaseEpoch, nowStr())
}

func (t txn) UpdateRoleLock(ctx context.Context, l store.RoleLock) error {
	return t.exec(ctx, `UPDATE bout_role_locks SET status = ?, lease_epoch = ?, updated_at = ? WHERE bout_id = ? AND request_id = ?`,
		l.Status, l.LeaseEpoch, nowStr(), l.BoutID, l.RequestID)
}

func (t txn) RoleLock(ctx context.Context, boutID, requestID string) (store.RoleLock, error) {
	return scanRoleLock(t.tx.QueryRowContext(ctx, `SELECT `+roleLockColumns+` FROM bout_role_locks WHERE bout_id = ? AND request_id = ?`, boutID, requestID))
}

func (t txn) RoleLocks(ctx context.Context, boutID string) ([]store.RoleLock, error) {
	rows, err := t.tx.QueryContext(ctx, `SELECT `+roleLockColumns+` FROM bout_role_locks WHERE bout_id = ? ORDER BY updated_at, request_id`, boutID)
	return collect(rows, err, scanRoleLock)
}

func (t txn) CountPendingRoleLocks(ctx context.Context, boutID string) (int, error) {
	var n int
	err := t.tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM bout_role_locks WHERE bout_id = ? AND status = 'pending'`, boutID).Scan(&n)
	return n, err
}

const eventColumns = `bout_id, created_at_ms, event_id, actor_name, actor_role, event_type, payload_json`

func scanEvent(row scanner) (store.Event, error) {
	var e store.Event
	return e, row.Scan(&e.BoutID, &e.CreatedAtMs, &e.EventID, &e.ActorName, &e.ActorRole, &e.EventType, &e.PayloadJSON)
}

func (t txn) InsertEvent(ctx context.Context, e store.Event) error {
	return t.exec(ctx, `INSERT INTO bout_events (`+eventColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		e.BoutID, e.CreatedAtMs, e.EventID, e.ActorName, e.ActorRole, e.EventType, e.PayloadJSON)
}

func (t txn) EventsSince(ctx context.Context, boutID string, sinceMs int64, limit int) ([]store.Event, error) {
	rows, err := t.tx.QueryContext(ctx, `SELECT `+eventColumns+` FROM bout_events WHERE bout_id = ? AND created_at_ms >= ?
		ORDER BY created_at_ms, event_id LIMIT ?`, boutID, sinceMs, limit)
	return collect(rows, err, scanEvent)
}

func (t txn) LatestEventMs(ctx context.Context, boutID string) (int64, error) {
	var ms int64
	err := t.tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(created_at_ms), 0) FROM bout_events WHERE bout_id = ?`, boutID).Scan(&ms)
	return ms, err
}

func (t txn) Idempotency(ctx context.Context, boutID, key string) (store.IdempotencyRecord, bool, error) {
	var rec store.IdempotencyRecord
	var createdStr string
	err := t.tx.QueryRowContext(ctx, `SELECT idempotency_key, request_hash, response_json, created_at FROM idempotency_keys
		WHERE bout_id = ? AND idempotency_key = ?`, boutID, key).Scan(&rec.Key, &rec.RequestHash, &rec.ResponseJSON, &createdStr)
	if errors.Is(err, sql.ErrNoRows) {
		return rec, false, nil
	}
	if err != nil {
		return rec, false, err
	}
	rec.CreatedAt, err = parseTime(createdStr)
	return rec, err == nil, err
}

func (t txn) InsertIdempotency(ctx context.Context, boutID string, rec store.IdempotencyRecord) error {
	now := nowStr()
	return t.exec(ctx, `INSERT INTO idempotency_keys (bout_id, idempotency_key, request_hash, response_json, created_at) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT (bout_id, idempotency_key) DO UPDATE SET request_hash = EXCLUDED.request_hash, response_json = EXCLUDED.response_json,
			created_at = EXCLUDED.created_at`, boutID, rec.Key, rec.RequestHash, rec.ResponseJSON, now)
}

func (t txn) DeleteExpiredIdempotency(ctx context.Context, before time.Time, limit int) (int64, error) {
	res, err := t.tx.ExecContext(ctx, `DELETE FROM idempotency_keys WHERE rowid IN (
		SELECT rowid FROM idempotency_keys WHERE created_at < ? LIMIT ?)`, formatTime(before), limit)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func (t txn) UpsertClocks(ctx context.Context, boutID string, clocks []store.Clock) error {
	for _, c := range clocks {
		if err := t.exec(ctx, `INSERT INTO bout_clocks (bout_id, clock_type, running, base_ms, started_at_server_ms, max_ms, count_down)
			VALUES (?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (bout_id, clock_type) DO UPDATE SET running = EXCLUDED.running, base_ms = EXCLUDED.base_ms,
				started_at_server_ms = EXCLUDED.started_at_server_ms, max_ms = EXCLUDED.max_ms, count_down = EXCLUDED.count_down`,
			boutID, c.Type, c.Running, c.BaseMs, c.StartedAtServerMs, c.MaxMs, c.CountDown); err != nil {
			return err
		}
	}
	return nil
}

func (t txn) InsertClockSnapshot(ctx context.Context, boutID string, s store.ClockSnapshot) error {
	return t.exec(ctx, `INSERT INTO bout_clock_snapshots (bout_id, snapshot_seq, clocks_json, jam_state_json, engine_json, at_ms, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`, boutID, s.Seq, s.ClocksJSON, s.JamStateJSON, s.EngineJSON, s.AtMs, nowStr())
}

func (t txn) LatestClockSnapshot(ctx context.Context, boutID string) (store.ClockSnapshot, error) {
	var s store.ClockSnapshot
	err := t.tx.QueryRowContext(ctx, `SELECT snapshot_seq, clocks_json, jam_state_json, engine_json, at_ms FROM bout_clock_snapshots
		WHERE bout_id = ? ORDER BY snapshot_seq DESC LIMIT 1`, boutID).Scan(&s.Seq, &s.ClocksJSON, &s.JamStateJSON, &s.EngineJSON, &s.AtMs)
	return s, notFound(err)
}

func (t txn) Timeouts(ctx context.Context, boutID string) ([]store.Timeout, error) {
	rows, err := t.tx.QueryContext(ctx, `SELECT timeout_id, period_no, jam_no, owner_type, is_review, review_retained FROM timeouts
		WHERE bout_id = ? ORDER BY timeout_id`, boutID)
	return collect(rows, err, func(row scanner) (store.Timeout, error) {
		var to store.Timeout
		return to, row.Scan(&to.ID, &to.Period, &to.Jam, &to.OwnerType, &to.IsReview, &to.ReviewRetained)
	})
}

func (t txn) PruneClockSnapshots(ctx context.Context, boutID string, keepAfterSeq int64) error {
	return t.exec(ctx, `DELETE FROM bout_clock_snapshots WHERE bout_id = ? AND snapshot_seq <= ?`, boutID, keepAfterSeq)
}

func (t txn) UpsertJam(ctx context.Context, boutID string, k store.JamKey, j store.Jam) error {
	return t.exec(ctx, `INSERT INTO jams (bout_id, period_no, jam_no, call_off, injury_continuation) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT (bout_id, period_no, jam_no) DO UPDATE SET call_off = EXCLUDED.call_off, injury_continuation = EXCLUDED.injury_continuation`,
		boutID, k.Period, k.Jam, j.CallOff, j.InjuryContinuation)
}

func (t txn) DeleteJam(ctx context.Context, boutID string, k store.JamKey) error {
	return t.exec(ctx, `DELETE FROM jams WHERE bout_id = ? AND period_no = ? AND jam_no = ?`, boutID, k.Period, k.Jam)
}

func (t txn) UpsertJamTeam(ctx context.Context, boutID string, k store.JamKey, teamID string, jt store.JamTeam) error {
	return t.exec(ctx, `INSERT INTO jam_teams (bout_id, period_no, jam_no, team_id, lead, lost_lead, star_pass, call_off, injury, no_initial, jam_points)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (bout_id, period_no, jam_no, team_id) DO UPDATE SET lead = EXCLUDED.lead, lost_lead = EXCLUDED.lost_lead,
			star_pass = EXCLUDED.star_pass, call_off = EXCLUDED.call_off, injury = EXCLUDED.injury, no_initial = EXCLUDED.no_initial,
			jam_points = EXCLUDED.jam_points`,
		boutID, k.Period, k.Jam, teamID, jt.Lead, jt.LostLead, jt.StarPass, jt.CallOff, jt.Injury, jt.NoInitial, jt.JamPoints)
}

func (t txn) DeleteJamTeam(ctx context.Context, boutID string, k store.JamKey, teamID string) error {
	return t.exec(ctx, `DELETE FROM jam_teams WHERE bout_id = ? AND period_no = ? AND jam_no = ? AND team_id = ?`, boutID, k.Period, k.Jam, teamID)
}

func (t txn) ReplaceScoringTrips(ctx context.Context, boutID string, k store.JamKey, teamID string, trips []store.ScoringTrip) error {
	if err := t.exec(ctx, `DELETE FROM scoring_trips WHERE bout_id = ? AND period_no = ? AND jam_no = ? AND team_id = ?`,
		boutID, k.Period, k.Jam, teamID); err != nil {
		return err
	}
	for _, tr := range trips {
		if err := t.exec(ctx, `INSERT INTO scoring_trips (bout_id, period_no, jam_no, team_id, trip_no, points, after_sp)
			VALUES (?, ?, ?, ?, ?, ?, ?)`, boutID, k.Period, k.Jam, teamID, tr.TripNo, tr.Points, tr.AfterSP); err != nil {
			return err
		}
	}
	return nil
}

func (t txn) ReplaceFieldings(ctx context.Context, boutID string, k store.JamKey, teamID string, fieldings []store.Fielding) error {
	if err := t.exec(ctx, `DELETE FROM fieldings WHERE bout_id = ? AND period_no = ? AND jam_no = ? AND team_id = ?`,
		boutID, k.Period, k.Jam, teamID); err != nil {
		return err
	}
	for _, f := range fieldings {
		if err := t.exec(ctx, `INSERT INTO fieldings (bout_id, period_no, jam_no, team_id, position, skater_id, not_on_track)
			VALUES (?, ?, ?, ?, ?, ?, ?)`, boutID, k.Period, k.Jam, teamID, f.Position, f.SkaterID, f.NotOnTrack); err != nil {
			return err
		}
	}
	return nil
}

func (t txn) UpsertPenalty(ctx context.Context, boutID string, p store.Penalty) error {
	return t.exec(ctx, `INSERT INTO penalties (bout_id, penalty_id, period_no, jam_no, team_id, skater_id, code, served, fo_exp)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (bout_id, penalty_id) DO UPDATE SET period_no = EXCLUDED.period_no, jam_no = EXCLUDED.jam_no, team_id = EXCLUDED.team_id,
			skater_id = EXCLUDED.skater_id, code = EXCLUDED.code, served = EXCLUDED.served, fo_exp = EXCLUDED.fo_exp`,
		boutID, p.ID, p.Period, p.Jam, p.TeamID, p.SkaterID, p.Code, p.Served, p.FoExp)
}

func (t txn) DeletePenalty(ctx context.Context, boutID, penaltyID string) error {
	return t.exec(ctx, `DELETE FROM penalties WHERE bout_id = ? AND penalty_id = ?`, boutID, penaltyID)
}

func (t txn) UpsertTimeout(ctx context.Context, boutID string, to store.Timeout) error {
	return t.exec(ctx, `INSERT INTO timeouts (bout_id, timeout_id, period_no, jam_no, owner_type, is_review, review_retained)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (bout_id, timeout_id) DO UPDATE SET period_no = EXCLUDED.period_no, jam_no = EXCLUDED.jam_no,
			owner_type = EXCLUDED.owner_type, is_review = EXCLUDED.is_review, review_retained = EXCLUDED.review_retained`,
		boutID, to.ID, to.Period, to.Jam, to.OwnerType, to.IsReview, to.ReviewRetained)
}

func (t txn) DeleteTimeout(ctx context.Context, boutID, timeoutID string) error {
	return t.exec(ctx, `DELETE FROM timeouts WHERE bout_id = ? AND timeout_id = ?`, boutID, timeoutID)
}

func (t txn) UpsertBoxTrip(ctx context.Context, boutID string, b store.BoxTrip) error {
	return t.exec(ctx, `INSERT INTO box_trips (bout_id, box_trip_id, period_no, start_jam_no, end_jam_no, team_id, skater_id, is_current,
			clock_running, base_ms, started_at_server_ms, detail_json)
		VALUES (?, ?, ?, ?, NULLIF(?, 0), ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (bout_id, box_trip_id) DO UPDATE SET period_no = EXCLUDED.period_no, start_jam_no = EXCLUDED.start_jam_no,
			end_jam_no = EXCLUDED.end_jam_no, team_id = EXCLUDED.team_id, skater_id = EXCLUDED.skater_id, is_current = EXCLUDED.is_current,
			clock_running = EXCLUDED.clock_running, base_ms = EXCLUDED.base_ms, started_at_server_ms = EXCLUDED.started_at_server_ms,
			detail_json = EXCLUDED.detail_json`,
		boutID, b.ID, b.Period, b.StartJam, b.EndJam, b.TeamID, b.SkaterID, b.IsCurrent, b.ClockRunning, b.BaseMs, b.StartedAtServerMs, b.DetailJSON)
}

func (t txn) DeleteBoxTrip(ctx context.Context, boutID, boxTripID string) error {
	return t.exec(ctx, `DELETE FROM box_trips WHERE bout_id = ? AND box_trip_id = ?`, boutID, boxTripID)
}

const sponsorColumns = `owner_id, sponsor_id, name, tier, asset_key, COALESCE(click_url, ''), display_ms, active`

func scanSponsor(row scanner) (store.Sponsor, error) {
	var s store.Sponsor
	return s, notFound(row.Scan(&s.OwnerID, &s.SponsorID, &s.Name, &s.Tier, &s.AssetKey, &s.ClickURL, &s.DisplayMs, &s.Active))
}

func (t txn) UpsertSponsor(ctx context.Context, s store.Sponsor) error {
	return t.exec(ctx, `INSERT INTO sponsors (owner_id, sponsor_id, name, tier, asset_key, click_url, display_ms, active)
		VALUES (?, ?, ?, ?, ?, NULLIF(?, ''), ?, ?)
		ON CONFLICT (owner_id, sponsor_id) DO UPDATE SET name = EXCLUDED.name, tier = EXCLUDED.tier, asset_key = EXCLUDED.asset_key,
			click_url = EXCLUDED.click_url, display_ms = EXCLUDED.display_ms, active = EXCLUDED.active`,
		s.OwnerID, s.SponsorID, s.Name, s.Tier, s.AssetKey, s.ClickURL, s.DisplayMs, s.Active)
}

func (t txn) Sponsor(ctx context.Context, ownerID, sponsorID string) (store.Sponsor, error) {
	return scanSponsor(t.tx.QueryRowContext(ctx, `SELECT `+sponsorColumns+` FROM sponsors WHERE owner_id = ? AND sponsor_id = ?`, ownerID, sponsorID))
}

func (t txn) DeleteSponsor(ctx context.Context, ownerID, sponsorID string) error {
	if err := t.exec(ctx, `DELETE FROM bout_sponsors WHERE owner_id = ? AND sponsor_id = ?`, ownerID, sponsorID); err != nil {
		return err
	}
	return t.exec(ctx, `DELETE FROM sponsors WHERE owner_id = ? AND sponsor_id = ?`, ownerID, sponsorID)
}

func (t txn) SponsorsByOwner(ctx context.Context, ownerID string) ([]store.Sponsor, error) {
	rows, err := t.tx.QueryContext(ctx, `SELECT `+sponsorColumns+` FROM sponsors WHERE owner_id = ? ORDER BY name, sponsor_id`, ownerID)
	return collect(rows, err, scanSponsor)
}

func (t txn) ReplaceBoutSponsors(ctx context.Context, boutID, ownerID string, sponsorIDs []string) error {
	if err := t.exec(ctx, `DELETE FROM bout_sponsors WHERE bout_id = ?`, boutID); err != nil {
		return err
	}
	for i, id := range sponsorIDs {
		if err := t.exec(ctx, `INSERT INTO bout_sponsors (bout_id, owner_id, sponsor_id, sort_order) VALUES (?, ?, ?, ?)`,
			boutID, ownerID, id, i); err != nil {
			return err
		}
	}
	return nil
}

func (t txn) BoutSponsorIDs(ctx context.Context, boutID string) ([]string, error) {
	rows, err := t.tx.QueryContext(ctx, `SELECT sponsor_id FROM bout_sponsors WHERE bout_id = ? ORDER BY sort_order, sponsor_id`, boutID)
	return collect(rows, err, func(r scanner) (string, error) {
		var id string
		return id, r.Scan(&id)
	})
}

func (t txn) BoutSponsorIDsFor(ctx context.Context, boutIDs []string) (map[string][]string, error) {
	out := make(map[string][]string, len(boutIDs))
	if len(boutIDs) == 0 {
		return out, nil
	}
	ids, err := json.Marshal(boutIDs)
	if err != nil {
		return nil, err
	}
	rows, err := t.tx.QueryContext(ctx, `SELECT bout_id, sponsor_id FROM bout_sponsors WHERE bout_id IN (SELECT value FROM json_each(?))
		ORDER BY bout_id, sort_order, sponsor_id`, string(ids))
	pairs, err := collect(rows, err, func(r scanner) ([2]string, error) {
		var p [2]string
		return p, r.Scan(&p[0], &p[1])
	})
	for _, p := range pairs {
		out[p[0]] = append(out[p[0]], p[1])
	}
	return out, err
}

func (t txn) BoutSponsors(ctx context.Context, boutID string) ([]store.Sponsor, error) {
	rows, err := t.tx.QueryContext(ctx, `SELECT s.owner_id, s.sponsor_id, s.name, s.tier, s.asset_key, COALESCE(s.click_url, ''), s.display_ms, s.active
		FROM bout_sponsors bs JOIN sponsors s ON s.owner_id = bs.owner_id AND s.sponsor_id = bs.sponsor_id
		WHERE bs.bout_id = ? AND s.active = 1 ORDER BY bs.sort_order, s.sponsor_id`, boutID)
	return collect(rows, err, scanSponsor)
}

func (t txn) UpsertStatsbookExport(ctx context.Context, e store.StatsbookExport) error {
	return t.exec(ctx, `INSERT INTO statsbook_exports (bout_id, status, s3_key, updated_at) VALUES (?, ?, NULLIF(?, ''), ?)
		ON CONFLICT (bout_id) DO UPDATE SET status = EXCLUDED.status, s3_key = EXCLUDED.s3_key, updated_at = EXCLUDED.updated_at`,
		e.BoutID, e.Status, e.S3Key, nowStr())
}

func (t txn) FinishStatsbookExport(ctx context.Context, e store.StatsbookExport, requestID string) error {
	return t.exec(ctx, `UPDATE statsbook_exports SET status = ?, s3_key = NULLIF(?, ''), updated_at = ?
		WHERE bout_id = ? AND status = 'queued' AND COALESCE(s3_key, '') = ?`, e.Status, e.S3Key, nowStr(), e.BoutID, requestID)
}

func (t txn) SaveStatsbookTemplate(ctx context.Context, userID, s3Key string) error {
	return t.exec(ctx, `INSERT INTO user_statsbook_templates (user_id, s3_key) VALUES (?, ?)
		ON CONFLICT (user_id) DO UPDATE SET s3_key = EXCLUDED.s3_key`, userID, s3Key)
}

func (t txn) HasStatsbookTemplate(ctx context.Context, userID string) (bool, error) {
	var exists bool
	err := t.tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM user_statsbook_templates WHERE user_id = ?)`, userID).Scan(&exists)
	return exists, err
}

func (t txn) StatsbookTemplateKey(ctx context.Context, userID string) (string, error) {
	var s3Key string
	err := t.tx.QueryRowContext(ctx, `SELECT s3_key FROM user_statsbook_templates WHERE user_id = ?`, userID).Scan(&s3Key)
	return s3Key, notFound(err)
}

func (t txn) DeleteStatsbookTemplate(ctx context.Context, userID string) error {
	return t.exec(ctx, `DELETE FROM user_statsbook_templates WHERE user_id = ?`, userID)
}

func (t txn) UserKeybindings(ctx context.Context, userID string) (store.UserKeybindings, error) {
	k := store.UserKeybindings{UserID: userID}
	var updatedStr string
	err := t.tx.QueryRowContext(ctx, `SELECT bindings_json, updated_at FROM user_keybindings WHERE user_id = ?`, userID).
		Scan(&k.BindingsJSON, &updatedStr)
	if err != nil {
		return k, notFound(err)
	}
	k.UpdatedAt, err = parseTime(updatedStr)
	return k, err
}

func (t txn) UpsertUserKeybindings(ctx context.Context, userID, bindingsJSON string) error {
	return t.exec(ctx, `INSERT INTO user_keybindings (user_id, bindings_json, updated_at) VALUES (?, ?, ?)
		ON CONFLICT (user_id) DO UPDATE SET bindings_json = EXCLUDED.bindings_json, updated_at = EXCLUDED.updated_at`,
		userID, bindingsJSON, nowStr())
}

func (t txn) StatsbookExport(ctx context.Context, boutID string) (store.StatsbookExport, error) {
	var e store.StatsbookExport
	var updatedStr string
	err := t.tx.QueryRowContext(ctx, `SELECT bout_id, status, COALESCE(s3_key, ''), updated_at FROM statsbook_exports WHERE bout_id = ?`, boutID).
		Scan(&e.BoutID, &e.Status, &e.S3Key, &updatedStr)
	if err != nil {
		return e, notFound(err)
	}
	e.UpdatedAt, err = parseTime(updatedStr)
	return e, err
}

func (t txn) UpsertCoachPlan(ctx context.Context, p store.CoachPlan) error {
	return t.exec(ctx, `INSERT INTO bout_coach_plans (bout_id, side, target_period, target_jam, jammer_id, pivot_id, blockers_json, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (bout_id, side) DO UPDATE SET
			target_period = EXCLUDED.target_period,
			target_jam = EXCLUDED.target_jam,
			jammer_id = EXCLUDED.jammer_id,
			pivot_id = EXCLUDED.pivot_id,
			blockers_json = EXCLUDED.blockers_json,
			updated_at = EXCLUDED.updated_at`,
		p.BoutID, p.Side, p.TargetPeriod, p.TargetJam, p.JammerID, p.PivotID, p.BlockersJSON, nowStr())
}

func (t txn) CoachPlan(ctx context.Context, boutID, side string) (store.CoachPlan, error) {
	var p store.CoachPlan
	var updatedStr string
	err := t.tx.QueryRowContext(ctx, `SELECT bout_id, side, target_period, target_jam, jammer_id, pivot_id, blockers_json, updated_at
		FROM bout_coach_plans WHERE bout_id = ? AND side = ?`, boutID, side).
		Scan(&p.BoutID, &p.Side, &p.TargetPeriod, &p.TargetJam, &p.JammerID, &p.PivotID, &p.BlockersJSON, &updatedStr)
	if err != nil {
		return p, notFound(err)
	}
	p.UpdatedAt, err = parseTime(updatedStr)
	return p, err
}

func (t txn) UpsertBoutCoHNSO(ctx context.Context, c store.BoutCoHNSO) error {
	return t.exec(ctx, `INSERT INTO bout_co_hnsos (bout_id, user_id, email, added_by, created_at)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT (bout_id, user_id) DO UPDATE SET email = EXCLUDED.email`,
		c.BoutID, c.UserID, c.Email, c.AddedBy, nowStr())
}

func (t txn) DeleteBoutCoHNSO(ctx context.Context, boutID, userID string) error {
	return t.exec(ctx, `DELETE FROM bout_co_hnsos WHERE bout_id = ? AND user_id = ?`, boutID, userID)
}

func (t txn) BoutCoHNSOs(ctx context.Context, boutID string) ([]store.BoutCoHNSO, error) {
	rows, err := t.tx.QueryContext(ctx, `SELECT bout_id, user_id, email, added_by, created_at
		FROM bout_co_hnsos WHERE bout_id = ? ORDER BY created_at, user_id`, boutID)
	return collect(rows, err, func(r scanner) (store.BoutCoHNSO, error) {
		var c store.BoutCoHNSO
		var createdStr string
		if err := r.Scan(&c.BoutID, &c.UserID, &c.Email, &c.AddedBy, &createdStr); err != nil {
			return c, err
		}
		var err error
		c.CreatedAt, err = parseTime(createdStr)
		return c, err
	})
}

func (t txn) IsBoutCoHNSO(ctx context.Context, boutID, userID string) (bool, error) {
	var exists int
	err := t.tx.QueryRowContext(ctx, `SELECT 1 FROM bout_co_hnsos WHERE bout_id = ? AND user_id = ?`, boutID, userID).Scan(&exists)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

func (t txn) BoutsByCoHNSO(ctx context.Context, userID string) ([]store.Bout, error) {
	rows, err := t.tx.QueryContext(ctx, `SELECT `+boutColumns+` FROM bouts
		WHERE bout_id IN (SELECT bout_id FROM bout_co_hnsos WHERE user_id = ?)
		ORDER BY created_at DESC, bout_id LIMIT 200`, userID)
	return collect(rows, err, scanBout)
}

func (t txn) UpdateUsername(ctx context.Context, userID, username string) error {
	if err := t.exec(ctx, `UPDATE users SET email = ? WHERE user_id = ?`, username, userID); err != nil {
		return err
	}
	return t.exec(ctx, `UPDATE bout_co_hnsos SET email = ? WHERE user_id = ?`, username, userID)
}

func (t txn) UpdateUserPassword(ctx context.Context, userID, passwordHash string) error {
	return t.exec(ctx, `UPDATE users SET password_hash = ? WHERE user_id = ?`, passwordHash, userID)
}

func (t txn) DeleteUser(ctx context.Context, userID string) error {
	teams, err := t.TeamsByOwner(ctx, userID)
	if err != nil {
		return err
	}
	for _, team := range teams {
		if err := t.exec(ctx, `DELETE FROM skaters WHERE team_id = ?`, team.ID); err != nil {
			return err
		}
	}
	for _, stmt := range []string{
		`DELETE FROM teams WHERE owner_id = ?`,
		`DELETE FROM bout_sponsors WHERE owner_id = ?`,
		`DELETE FROM sponsors WHERE owner_id = ?`,
		`DELETE FROM bout_co_hnsos WHERE user_id = ?`,
		`UPDATE bout_co_hnsos SET added_by = '' WHERE added_by = ?`,
		`DELETE FROM user_statsbook_templates WHERE user_id = ?`,
		`DELETE FROM user_keybindings WHERE user_id = ?`,
		`DELETE FROM user_passkeys WHERE user_id = ?`,
		`DELETE FROM webauthn_challenges WHERE user_id = ?`,
		`DELETE FROM user_recovery_codes WHERE user_id = ?`,
		`DELETE FROM users WHERE user_id = ?`,
	} {
		if err := t.exec(ctx, stmt, userID); err != nil {
			return err
		}
	}
	return nil
}

func scanPasskey(r scanner) (store.UserPasskey, error) {
	var p store.UserPasskey
	var signCount int64
	var createdStr string
	var lastUsed sql.NullString
	if err := r.Scan(&p.CredentialID, &p.UserID, &p.Name, &p.AAGUID, &p.CredentialJSON, &signCount, &createdStr, &lastUsed); err != nil {
		return p, notFound(err)
	}
	if signCount > 0 {
		p.SignCount = uint32(signCount)
	}
	var err error
	p.CreatedAt, err = parseTime(createdStr)
	if err != nil {
		return p, err
	}
	if lastUsed.Valid && lastUsed.String != "" {
		ts, err := parseTime(lastUsed.String)
		if err != nil {
			return p, err
		}
		p.LastUsedAt = &ts
	}
	return p, nil
}

func (t txn) InsertPasskey(ctx context.Context, p store.UserPasskey) error {
	return t.exec(ctx, `INSERT INTO user_passkeys (credential_id, user_id, name, aaguid, credential_json, sign_count, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`,
		p.CredentialID, p.UserID, p.Name, p.AAGUID, p.CredentialJSON, int64(p.SignCount), formatTime(p.CreatedAt))
}

func (t txn) PasskeyByID(ctx context.Context, credentialID string) (store.UserPasskey, error) {
	return scanPasskey(t.tx.QueryRowContext(ctx, `SELECT credential_id, user_id, name, aaguid, credential_json, sign_count, created_at, last_used_at
		FROM user_passkeys WHERE credential_id = ?`, credentialID))
}

func (t txn) PasskeysByUser(ctx context.Context, userID string) ([]store.UserPasskey, error) {
	rows, err := t.tx.QueryContext(ctx, `SELECT credential_id, user_id, name, aaguid, credential_json, sign_count, created_at, last_used_at
		FROM user_passkeys WHERE user_id = ? ORDER BY created_at, credential_id`, userID)
	return collect(rows, err, scanPasskey)
}

func (t txn) UpdatePasskeyUsage(ctx context.Context, credentialID, credentialJSON string, signCount uint32, lastUsedAt time.Time) error {
	return t.exec(ctx, `UPDATE user_passkeys SET credential_json = ?, sign_count = ?, last_used_at = ? WHERE credential_id = ?`,
		credentialJSON, int64(signCount), formatTime(lastUsedAt), credentialID)
}

func (t txn) RenamePasskey(ctx context.Context, userID, credentialID, name string) (bool, error) {
	res, err := t.tx.ExecContext(ctx, `UPDATE user_passkeys SET name = ? WHERE user_id = ? AND credential_id = ?`, name, userID, credentialID)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

func (t txn) DeletePasskey(ctx context.Context, userID, credentialID string) (bool, error) {
	res, err := t.tx.ExecContext(ctx, `DELETE FROM user_passkeys WHERE user_id = ? AND credential_id = ?`, userID, credentialID)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

func (t txn) InsertWebAuthnChallenge(ctx context.Context, c store.WebAuthnChallenge, now time.Time) error {
	if err := t.exec(ctx, `DELETE FROM webauthn_challenges WHERE challenge_id IN (
		SELECT challenge_id FROM webauthn_challenges WHERE expires_at < ? LIMIT 50
	)`, formatTime(now)); err != nil {
		return err
	}
	return t.exec(ctx, `INSERT INTO webauthn_challenges (challenge_id, purpose, user_id, session_json, expires_at)
		VALUES (?, ?, ?, ?, ?)`,
		c.ChallengeID, c.Purpose, c.UserID, c.SessionJSON, formatTime(c.ExpiresAt))
}

func (t txn) ConsumeWebAuthnChallenge(ctx context.Context, challengeID, purpose string) (store.WebAuthnChallenge, error) {
	var c store.WebAuthnChallenge
	var expStr string
	err := t.tx.QueryRowContext(ctx, `SELECT challenge_id, purpose, user_id, session_json, expires_at
		FROM webauthn_challenges WHERE challenge_id = ? AND purpose = ?`, challengeID, purpose).
		Scan(&c.ChallengeID, &c.Purpose, &c.UserID, &c.SessionJSON, &expStr)
	if err != nil {
		return c, notFound(err)
	}
	res, err := t.tx.ExecContext(ctx, `DELETE FROM webauthn_challenges WHERE challenge_id = ?`, challengeID)
	if err != nil {
		return c, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return c, err
	}
	if n == 0 {
		return store.WebAuthnChallenge{}, store.ErrNotFound
	}
	c.ExpiresAt, err = parseTime(expStr)
	if err != nil {
		return c, err
	}
	return c, nil
}

func (t txn) ReplaceRecoveryCodes(ctx context.Context, userID string, codeHashes []string, createdAt time.Time) error {
	if err := t.exec(ctx, `DELETE FROM user_recovery_codes WHERE user_id = ?`, userID); err != nil {
		return err
	}
	ts := formatTime(createdAt)
	for _, h := range codeHashes {
		if err := t.exec(ctx, `INSERT INTO user_recovery_codes (user_id, code_hash, created_at) VALUES (?, ?, ?)`,
			userID, h, ts); err != nil {
			return err
		}
	}
	return nil
}

func (t txn) CountRecoveryCodes(ctx context.Context, userID string) (int, error) {
	var n int
	err := t.tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM user_recovery_codes WHERE user_id = ?`, userID).Scan(&n)
	return n, err
}

func (t txn) HasRecoveryCode(ctx context.Context, userID, codeHash string) (bool, error) {
	var n int
	err := t.tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM user_recovery_codes WHERE user_id = ? AND code_hash = ?`, userID, codeHash).Scan(&n)
	return n > 0, err
}

func (t txn) ConsumeRecoveryCode(ctx context.Context, userID, codeHash string) (bool, error) {
	res, err := t.tx.ExecContext(ctx, `DELETE FROM user_recovery_codes WHERE user_id = ? AND code_hash = ?`, userID, codeHash)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}
