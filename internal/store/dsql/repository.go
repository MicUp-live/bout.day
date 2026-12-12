package dsql

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"jamline/internal/store"
)

// Sixteen full-jitter attempts (8 ms doubling to a 512 ms cap) drain a dozen writers contending on one bout's shared rows,
// which the contract test showed twelve attempts could not, while capping total backoff near 5 s inside API Gateway's 30 s timeout.
const (
	maxAttempts = 16
	baseBackoff = 8 * time.Millisecond
	maxBackoff  = 512 * time.Millisecond
)

type Repository struct {
	pool    *pgxpool.Pool
	retries atomic.Int64
}

func New(pool *pgxpool.Pool) *Repository {
	return &Repository{pool: pool}
}

// ConflictRetries counts SQLSTATE 40001 aborts that WithTx recovered by re-running the transaction.
func (r *Repository) ConflictRetries() int64 {
	return r.retries.Load()
}

// IsSerializationFailure reports a transaction that lost a write race and should be re-run. Two commands on one bout
// both claim the next bout_clock_snapshots sequence; Aurora DSQL reports that as an OCC 40001 at commit, while
// PostgreSQL reports the losing insert as a unique violation on the ring's primary key.
func IsSerializationFailure(err error) bool {
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		return false
	}
	return pgErr.Code == "40001" || pgErr.Code == "23505" && pgErr.ConstraintName == "bout_clock_snapshots_pkey"
}

func (r *Repository) WithTx(ctx context.Context, fn func(context.Context, store.Tx) error) error {
	for attempt := 1; ; attempt++ {
		err := r.attempt(ctx, fn)
		if err == nil || !IsSerializationFailure(err) {
			return err
		}
		if attempt == maxAttempts {
			return fmt.Errorf("transaction abandoned after %d conflicting attempts: %w", attempt, err)
		}
		r.retries.Add(1)
		backoff := min(maxBackoff, baseBackoff<<(attempt-1))
		timer := time.NewTimer(rand.N(backoff) + time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

// Repeatable read matches Aurora DSQL's only isolation level, so PostgreSQL 16 raises 40001 where DSQL's OCC would.
func (r *Repository) attempt(ctx context.Context, fn func(context.Context, store.Tx) error) error {
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead})
	if err != nil {
		return err
	}
	defer tx.Rollback(context.WithoutCancel(ctx))
	if err := fn(ctx, txn{tx}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

type txn struct {
	tx pgx.Tx
}

func notFound(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return store.ErrNotFound
	}
	return err
}

func collect[T any](rows pgx.Rows, err error, scan func(pgx.Row) (T, error)) ([]T, error) {
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (T, error) { return scan(row) })
}

func (t txn) exec(ctx context.Context, sql string, args ...any) error {
	_, err := t.tx.Exec(ctx, sql, args...)
	return err
}

func (t txn) InsertUser(ctx context.Context, u store.User) error {
	return t.exec(ctx, `INSERT INTO users (user_id, email, password_hash) VALUES ($1, $2, $3)`, u.ID, u.Email, u.PasswordHash)
}

func scanUser(row pgx.Row) (store.User, error) {
	var u store.User
	return u, notFound(row.Scan(&u.ID, &u.Email, &u.PasswordHash))
}

func (t txn) UserByEmail(ctx context.Context, email string) (store.User, error) {
	return scanUser(t.tx.QueryRow(ctx, `SELECT user_id, email, password_hash FROM users WHERE email = $1`, email))
}

func (t txn) UserByID(ctx context.Context, id string) (store.User, error) {
	return scanUser(t.tx.QueryRow(ctx, `SELECT user_id, email, password_hash FROM users WHERE user_id = $1`, id))
}

func scanTeam(row pgx.Row) (store.Team, error) {
	var tm store.Team
	return tm, notFound(row.Scan(&tm.ID, &tm.OwnerID, &tm.Name, &tm.ColorHex))
}

func (t txn) InsertTeam(ctx context.Context, tm store.Team) error {
	return t.exec(ctx, `INSERT INTO teams (team_id, owner_id, name, color_hex) VALUES ($1, $2, $3, $4)`, tm.ID, tm.OwnerID, tm.Name, tm.ColorHex)
}

func (t txn) Team(ctx context.Context, teamID string) (store.Team, error) {
	return scanTeam(t.tx.QueryRow(ctx, `SELECT team_id, owner_id, name, color_hex FROM teams WHERE team_id = $1`, teamID))
}

func (t txn) TeamsByOwner(ctx context.Context, ownerID string) ([]store.Team, error) {
	rows, err := t.tx.Query(ctx, `SELECT team_id, owner_id, name, color_hex FROM teams WHERE owner_id = $1 ORDER BY name, team_id`, ownerID)
	return collect(rows, err, scanTeam)
}

func (t txn) UpdateTeam(ctx context.Context, ownerID, teamID, name, colorHex string) error {
	return t.exec(ctx, `UPDATE teams SET name = $3, color_hex = $4 WHERE owner_id = $1 AND team_id = $2`, ownerID, teamID, name, colorHex)
}

func (t txn) TeamInUseByBout(ctx context.Context, ownerID, teamID string) (bool, error) {
	var inUse bool
	err := t.tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM bouts WHERE owner_id = $1 AND (home_team_id = $2 OR away_team_id = $2))`, ownerID, teamID).Scan(&inUse)
	return inUse, err
}

func (t txn) DeleteTeam(ctx context.Context, ownerID, teamID string) error {
	if err := t.exec(ctx, `DELETE FROM skaters WHERE team_id = $1`, teamID); err != nil {
		return err
	}
	return t.exec(ctx, `DELETE FROM teams WHERE owner_id = $1 AND team_id = $2`, ownerID, teamID)
}

func (t txn) ReplaceSkaters(ctx context.Context, teamID string, skaters []store.Skater) error {
	if err := t.exec(ctx, `DELETE FROM skaters WHERE team_id = $1`, teamID); err != nil {
		return err
	}
	for _, s := range skaters {
		if err := t.exec(ctx, `INSERT INTO skaters (skater_id, team_id, number, name) VALUES ($1, $2, $3, $4)`, s.ID, teamID, s.Number, s.Name); err != nil {
			return err
		}
	}
	return nil
}

func (t txn) Skaters(ctx context.Context, teamID string) ([]store.Skater, error) {
	rows, err := t.tx.Query(ctx, `SELECT skater_id, team_id, number, name FROM skaters WHERE team_id = $1 ORDER BY number, skater_id`, teamID)
	return collect(rows, err, func(row pgx.Row) (store.Skater, error) {
		var s store.Skater
		return s, row.Scan(&s.ID, &s.TeamID, &s.Number, &s.Name)
	})
}

func (t txn) SkatersByOwner(ctx context.Context, ownerID string) ([]store.Skater, error) {
	rows, err := t.tx.Query(ctx, `SELECT s.skater_id, s.team_id, s.number, s.name FROM skaters s JOIN teams t ON t.team_id = s.team_id
		WHERE t.owner_id = $1 ORDER BY s.team_id, s.number, s.skater_id`, ownerID)
	return collect(rows, err, func(row pgx.Row) (store.Skater, error) {
		var s store.Skater
		return s, row.Scan(&s.ID, &s.TeamID, &s.Number, &s.Name)
	})
}

const boutColumns = `bout_id, short_code, join_pin, owner_id, home_team_id, away_team_id, title, venue,
	COALESCE(to_char(event_date, 'YYYY-MM-DD'), ''), sanctioning_body, ruleset_id, ruleset_json, status, created_at`

func scanBout(row pgx.Row) (store.Bout, error) {
	var b store.Bout
	err := row.Scan(&b.ID, &b.ShortCode, &b.JoinPIN, &b.OwnerID, &b.HomeTeamID, &b.AwayTeamID, &b.Title, &b.Venue, &b.EventDate,
		&b.SanctioningBody, &b.RulesetID, &b.RulesetJSON, &b.Status, &b.CreatedAt)
	return b, notFound(err)
}

func (t txn) InsertBout(ctx context.Context, b store.Bout) error {
	err := t.exec(ctx, `INSERT INTO bouts (bout_id, short_code, join_pin, owner_id, home_team_id, away_team_id, title, venue, event_date,
		sanctioning_body, ruleset_id, ruleset_json, status) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, NULLIF($9, '')::date, $10, $11, $12, $13)`,
		b.ID, b.ShortCode, b.JoinPIN, b.OwnerID, b.HomeTeamID, b.AwayTeamID, b.Title, b.Venue, b.EventDate, b.SanctioningBody,
		b.RulesetID, b.RulesetJSON, b.Status)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == "idx_bouts_short_code" {
		return fmt.Errorf("%w: %w", store.ErrDuplicateShortCode, err)
	}
	return err
}

func (t txn) Bout(ctx context.Context, boutID string) (store.Bout, error) {
	return scanBout(t.tx.QueryRow(ctx, `SELECT `+boutColumns+` FROM bouts WHERE bout_id = $1`, boutID))
}

func (t txn) BoutByShortCode(ctx context.Context, shortCode string) (store.Bout, error) {
	return scanBout(t.tx.QueryRow(ctx, `SELECT `+boutColumns+` FROM bouts WHERE short_code = $1`, shortCode))
}

func (t txn) BoutsByOwner(ctx context.Context, ownerID string) ([]store.Bout, error) {
	rows, err := t.tx.Query(ctx, `SELECT `+boutColumns+` FROM bouts WHERE owner_id = $1 ORDER BY created_at DESC, bout_id LIMIT 200`, ownerID)
	return collect(rows, err, scanBout)
}

func (t txn) UpdateBout(ctx context.Context, boutID, title, venue, eventDate, sanctioningBody string) error {
	return t.exec(ctx, `UPDATE bouts SET title = $2, venue = $3, event_date = NULLIF($4, '')::date, sanctioning_body = $5 WHERE bout_id = $1`,
		boutID, title, venue, eventDate, sanctioningBody)
}

func (t txn) UpdateBoutRuleset(ctx context.Context, boutID, rulesetID, rulesetJSON string) error {
	return t.exec(ctx, `UPDATE bouts SET ruleset_id = $2, ruleset_json = $3 WHERE bout_id = $1`, boutID, rulesetID, rulesetJSON)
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
		if err := t.exec(ctx, `DELETE FROM `+table+` WHERE bout_id = $1`, boutID); err != nil {
			return err
		}
	}
	return nil
}

func (t txn) MarkBoutDeleting(ctx context.Context, boutID string) error {
	return t.exec(ctx, `UPDATE bouts SET status = $2 WHERE bout_id = $1`, boutID, store.BoutDeleting)
}

func (t txn) DeleteBoutEventsBatch(ctx context.Context, boutID string, limit int) (int64, error) {
	tag, err := t.tx.Exec(ctx, `DELETE FROM bout_events WHERE (bout_id, created_at_ms, event_id) IN (
		SELECT bout_id, created_at_ms, event_id FROM bout_events WHERE bout_id = $1 LIMIT $2)`, boutID, limit)
	return tag.RowsAffected(), err
}

func (t txn) DeleteBoutIdempotencyBatch(ctx context.Context, boutID string, limit int) (int64, error) {
	tag, err := t.tx.Exec(ctx, `DELETE FROM idempotency_keys WHERE (bout_id, idempotency_key) IN (
		SELECT bout_id, idempotency_key FROM idempotency_keys WHERE bout_id = $1 LIMIT $2)`, boutID, limit)
	return tag.RowsAffected(), err
}

func (t txn) LockBoutStatus(ctx context.Context, boutID string) (store.Bout, error) {
	return scanBout(t.tx.QueryRow(ctx, `SELECT `+boutColumns+` FROM bouts WHERE bout_id = $1 FOR UPDATE`, boutID))
}

func (t txn) UpdateBoutSummary(ctx context.Context, boutID string, s store.BoutSummary) error {
	return t.exec(ctx, `UPDATE bouts SET status = $2, current_period = $3, current_jam = $4, in_jam = $5, in_overtime = $6, in_sudden_score = $7
		WHERE bout_id = $1`, boutID, s.Status, s.CurrentPeriod, s.CurrentJam, s.InJam, s.InOvertime, s.InSuddenScore)
}

func (t txn) SetJoinPIN(ctx context.Context, boutID, pin string) error {
	return t.exec(ctx, `UPDATE bouts SET join_pin = $2 WHERE bout_id = $1`, boutID, pin)
}

func (t txn) InsertBoutTeam(ctx context.Context, boutID string, bt store.BoutTeam) error {
	return t.exec(ctx, `INSERT INTO bout_teams (bout_id, team_id, side, timeouts_left, reviews_left) VALUES ($1, $2, $3, $4, $5)`,
		boutID, bt.TeamID, bt.Side, bt.TimeoutsLeft, bt.ReviewsLeft)
}

func (t txn) UpdateBoutTeam(ctx context.Context, boutID string, bt store.BoutTeam) error {
	return t.exec(ctx, `UPDATE bout_teams SET timeouts_left = $3, reviews_left = $4 WHERE bout_id = $1 AND team_id = $2`,
		boutID, bt.TeamID, bt.TimeoutsLeft, bt.ReviewsLeft)
}

func (t txn) BoutTeams(ctx context.Context, boutID string) ([]store.BoutTeam, error) {
	rows, err := t.tx.Query(ctx, `SELECT team_id, side, timeouts_left, reviews_left FROM bout_teams WHERE bout_id = $1 ORDER BY side DESC`, boutID)
	return collect(rows, err, func(row pgx.Row) (store.BoutTeam, error) {
		var bt store.BoutTeam
		return bt, row.Scan(&bt.TeamID, &bt.Side, &bt.TimeoutsLeft, &bt.ReviewsLeft)
	})
}

func scanLease(row pgx.Row) (store.RoleLease, error) {
	var l store.RoleLease
	return l, notFound(row.Scan(&l.Role, &l.ActiveDeviceID, &l.LeaseEpoch))
}

func (t txn) InsertRoleLease(ctx context.Context, boutID string, l store.RoleLease) error {
	return t.exec(ctx, `INSERT INTO bout_role_leases (bout_id, role, active_device_id, lease_epoch) VALUES ($1, $2, NULLIF($3, ''), $4)`,
		boutID, l.Role, l.ActiveDeviceID, l.LeaseEpoch)
}

func (t txn) RoleLeaseForUpdate(ctx context.Context, boutID, role string) (store.RoleLease, error) {
	return scanLease(t.tx.QueryRow(ctx, `SELECT role, COALESCE(active_device_id, ''), lease_epoch FROM bout_role_leases
		WHERE bout_id = $1 AND role = $2 FOR UPDATE`, boutID, role))
}

func (t txn) RoleLeases(ctx context.Context, boutID string) ([]store.RoleLease, error) {
	rows, err := t.tx.Query(ctx, `SELECT role, COALESCE(active_device_id, ''), lease_epoch FROM bout_role_leases WHERE bout_id = $1 ORDER BY role`, boutID)
	return collect(rows, err, scanLease)
}

func (t txn) UpdateRoleLease(ctx context.Context, boutID string, l store.RoleLease) error {
	return t.exec(ctx, `UPDATE bout_role_leases SET active_device_id = NULLIF($3, ''), lease_epoch = $4 WHERE bout_id = $1 AND role = $2`,
		boutID, l.Role, l.ActiveDeviceID, l.LeaseEpoch)
}

func (t txn) BumpAllRoleLeases(ctx context.Context, boutID string) error {
	return t.exec(ctx, `UPDATE bout_role_leases SET lease_epoch = lease_epoch + 1 WHERE bout_id = $1`, boutID)
}

const roleLockColumns = `bout_id, request_id, claim_secret_hash, role, device_id, official_name, status, lease_epoch, updated_at`

func scanRoleLock(row pgx.Row) (store.RoleLock, error) {
	var l store.RoleLock
	err := row.Scan(&l.BoutID, &l.RequestID, &l.ClaimSecretHash, &l.Role, &l.DeviceID, &l.OfficialName, &l.Status, &l.LeaseEpoch, &l.UpdatedAt)
	return l, notFound(err)
}

func (t txn) InsertRoleLock(ctx context.Context, l store.RoleLock) error {
	return t.exec(ctx, `INSERT INTO bout_role_locks (bout_id, request_id, claim_secret_hash, role, device_id, official_name, status, lease_epoch)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`, l.BoutID, l.RequestID, l.ClaimSecretHash, l.Role, l.DeviceID, l.OfficialName, l.Status, l.LeaseEpoch)
}

func (t txn) UpdateRoleLock(ctx context.Context, l store.RoleLock) error {
	return t.exec(ctx, `UPDATE bout_role_locks SET status = $3, lease_epoch = $4, updated_at = NOW() WHERE bout_id = $1 AND request_id = $2`,
		l.BoutID, l.RequestID, l.Status, l.LeaseEpoch)
}

func (t txn) RoleLock(ctx context.Context, boutID, requestID string) (store.RoleLock, error) {
	return scanRoleLock(t.tx.QueryRow(ctx, `SELECT `+roleLockColumns+` FROM bout_role_locks WHERE bout_id = $1 AND request_id = $2`, boutID, requestID))
}

func (t txn) RoleLocks(ctx context.Context, boutID string) ([]store.RoleLock, error) {
	rows, err := t.tx.Query(ctx, `SELECT `+roleLockColumns+` FROM bout_role_locks WHERE bout_id = $1 ORDER BY updated_at, request_id`, boutID)
	return collect(rows, err, scanRoleLock)
}

func (t txn) CountPendingRoleLocks(ctx context.Context, boutID string) (int, error) {
	var n int
	err := t.tx.QueryRow(ctx, `SELECT COUNT(*) FROM bout_role_locks WHERE bout_id = $1 AND status = 'pending'`, boutID).Scan(&n)
	return n, err
}

func scanEvent(row pgx.Row) (store.Event, error) {
	var e store.Event
	return e, row.Scan(&e.BoutID, &e.CreatedAtMs, &e.EventID, &e.ActorName, &e.ActorRole, &e.EventType, &e.PayloadJSON)
}

const eventColumns = `bout_id, created_at_ms, event_id, actor_name, actor_role, event_type, payload_json`

func (t txn) InsertEvent(ctx context.Context, e store.Event) error {
	return t.exec(ctx, `INSERT INTO bout_events (`+eventColumns+`) VALUES ($1, $2, $3, $4, $5, $6, $7)`,
		e.BoutID, e.CreatedAtMs, e.EventID, e.ActorName, e.ActorRole, e.EventType, e.PayloadJSON)
}

func (t txn) EventsSince(ctx context.Context, boutID string, sinceMs int64, limit int) ([]store.Event, error) {
	rows, err := t.tx.Query(ctx, `SELECT `+eventColumns+` FROM bout_events WHERE bout_id = $1 AND created_at_ms >= $2
		ORDER BY created_at_ms, event_id LIMIT $3`, boutID, sinceMs, limit)
	return collect(rows, err, scanEvent)
}

func (t txn) LatestEventMs(ctx context.Context, boutID string) (int64, error) {
	var ms int64
	err := t.tx.QueryRow(ctx, `SELECT COALESCE(MAX(created_at_ms), 0) FROM bout_events WHERE bout_id = $1`, boutID).Scan(&ms)
	return ms, err
}

func (t txn) Idempotency(ctx context.Context, boutID, key string) (store.IdempotencyRecord, bool, error) {
	var rec store.IdempotencyRecord
	err := t.tx.QueryRow(ctx, `SELECT idempotency_key, request_hash, response_json, created_at FROM idempotency_keys
		WHERE bout_id = $1 AND idempotency_key = $2`, boutID, key).Scan(&rec.Key, &rec.RequestHash, &rec.ResponseJSON, &rec.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return rec, false, nil
	}
	return rec, err == nil, err
}

func (t txn) InsertIdempotency(ctx context.Context, boutID string, rec store.IdempotencyRecord) error {
	return t.exec(ctx, `INSERT INTO idempotency_keys (bout_id, idempotency_key, request_hash, response_json) VALUES ($1, $2, $3, $4)
		ON CONFLICT (bout_id, idempotency_key) DO UPDATE SET request_hash = EXCLUDED.request_hash, response_json = EXCLUDED.response_json,
			created_at = NOW()`, boutID, rec.Key, rec.RequestHash, rec.ResponseJSON)
}

// DSQL caps a transaction at 3,000 modified rows, so expired keys are deleted in bounded batches.
func (t txn) DeleteExpiredIdempotency(ctx context.Context, before time.Time, limit int) (int64, error) {
	tag, err := t.tx.Exec(ctx, `DELETE FROM idempotency_keys WHERE (bout_id, idempotency_key) IN (
		SELECT bout_id, idempotency_key FROM idempotency_keys WHERE created_at < $1 LIMIT $2)`, before, limit)
	return tag.RowsAffected(), err
}

func (t txn) UpsertClocks(ctx context.Context, boutID string, clocks []store.Clock) error {
	for _, c := range clocks {
		if err := t.exec(ctx, `INSERT INTO bout_clocks (bout_id, clock_type, running, base_ms, started_at_server_ms, max_ms, count_down)
			VALUES ($1, $2, $3, $4, $5, $6, $7)
			ON CONFLICT (bout_id, clock_type) DO UPDATE SET running = EXCLUDED.running, base_ms = EXCLUDED.base_ms,
				started_at_server_ms = EXCLUDED.started_at_server_ms, max_ms = EXCLUDED.max_ms, count_down = EXCLUDED.count_down`,
			boutID, c.Type, c.Running, c.BaseMs, c.StartedAtServerMs, c.MaxMs, c.CountDown); err != nil {
			return err
		}
	}
	return nil
}

func (t txn) InsertClockSnapshot(ctx context.Context, boutID string, s store.ClockSnapshot) error {
	return t.exec(ctx, `INSERT INTO bout_clock_snapshots (bout_id, snapshot_seq, clocks_json, jam_state_json, engine_json, at_ms)
		VALUES ($1, $2, $3, $4, $5, $6)`, boutID, s.Seq, s.ClocksJSON, s.JamStateJSON, s.EngineJSON, s.AtMs)
}

func (t txn) LatestClockSnapshot(ctx context.Context, boutID string) (store.ClockSnapshot, error) {
	var s store.ClockSnapshot
	err := t.tx.QueryRow(ctx, `SELECT snapshot_seq, clocks_json, jam_state_json, engine_json, at_ms FROM bout_clock_snapshots
		WHERE bout_id = $1 ORDER BY snapshot_seq DESC LIMIT 1`, boutID).Scan(&s.Seq, &s.ClocksJSON, &s.JamStateJSON, &s.EngineJSON, &s.AtMs)
	if errors.Is(err, pgx.ErrNoRows) {
		return s, store.ErrNotFound
	}
	return s, err
}

func (t txn) Timeouts(ctx context.Context, boutID string) ([]store.Timeout, error) {
	rows, err := t.tx.Query(ctx, `SELECT timeout_id, period_no, jam_no, owner_type, is_review, review_retained FROM timeouts
		WHERE bout_id = $1 ORDER BY timeout_id`, boutID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (store.Timeout, error) {
		var to store.Timeout
		err := r.Scan(&to.ID, &to.Period, &to.Jam, &to.OwnerType, &to.IsReview, &to.ReviewRetained)
		return to, err
	})
}

func (t txn) PruneClockSnapshots(ctx context.Context, boutID string, keepAfterSeq int64) error {
	return t.exec(ctx, `DELETE FROM bout_clock_snapshots WHERE bout_id = $1 AND snapshot_seq <= $2`, boutID, keepAfterSeq)
}

func (t txn) UpsertJam(ctx context.Context, boutID string, k store.JamKey, j store.Jam) error {
	return t.exec(ctx, `INSERT INTO jams (bout_id, period_no, jam_no, call_off, injury_continuation) VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (bout_id, period_no, jam_no) DO UPDATE SET call_off = EXCLUDED.call_off, injury_continuation = EXCLUDED.injury_continuation`,
		boutID, k.Period, k.Jam, j.CallOff, j.InjuryContinuation)
}

func (t txn) DeleteJam(ctx context.Context, boutID string, k store.JamKey) error {
	return t.exec(ctx, `DELETE FROM jams WHERE bout_id = $1 AND period_no = $2 AND jam_no = $3`, boutID, k.Period, k.Jam)
}

func (t txn) UpsertJamTeam(ctx context.Context, boutID string, k store.JamKey, teamID string, jt store.JamTeam) error {
	return t.exec(ctx, `INSERT INTO jam_teams (bout_id, period_no, jam_no, team_id, lead, lost_lead, star_pass, call_off, injury, no_initial, jam_points)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
		ON CONFLICT (bout_id, period_no, jam_no, team_id) DO UPDATE SET lead = EXCLUDED.lead, lost_lead = EXCLUDED.lost_lead,
			star_pass = EXCLUDED.star_pass, call_off = EXCLUDED.call_off, injury = EXCLUDED.injury, no_initial = EXCLUDED.no_initial,
			jam_points = EXCLUDED.jam_points`,
		boutID, k.Period, k.Jam, teamID, jt.Lead, jt.LostLead, jt.StarPass, jt.CallOff, jt.Injury, jt.NoInitial, jt.JamPoints)
}

func (t txn) DeleteJamTeam(ctx context.Context, boutID string, k store.JamKey, teamID string) error {
	return t.exec(ctx, `DELETE FROM jam_teams WHERE bout_id = $1 AND period_no = $2 AND jam_no = $3 AND team_id = $4`, boutID, k.Period, k.Jam, teamID)
}

func (t txn) ReplaceScoringTrips(ctx context.Context, boutID string, k store.JamKey, teamID string, trips []store.ScoringTrip) error {
	if err := t.exec(ctx, `DELETE FROM scoring_trips WHERE bout_id = $1 AND period_no = $2 AND jam_no = $3 AND team_id = $4`,
		boutID, k.Period, k.Jam, teamID); err != nil {
		return err
	}
	for _, tr := range trips {
		if err := t.exec(ctx, `INSERT INTO scoring_trips (bout_id, period_no, jam_no, team_id, trip_no, points, after_sp)
			VALUES ($1, $2, $3, $4, $5, $6, $7)`, boutID, k.Period, k.Jam, teamID, tr.TripNo, tr.Points, tr.AfterSP); err != nil {
			return err
		}
	}
	return nil
}

func (t txn) ReplaceFieldings(ctx context.Context, boutID string, k store.JamKey, teamID string, fieldings []store.Fielding) error {
	if err := t.exec(ctx, `DELETE FROM fieldings WHERE bout_id = $1 AND period_no = $2 AND jam_no = $3 AND team_id = $4`,
		boutID, k.Period, k.Jam, teamID); err != nil {
		return err
	}
	for _, f := range fieldings {
		if err := t.exec(ctx, `INSERT INTO fieldings (bout_id, period_no, jam_no, team_id, position, skater_id, not_on_track)
			VALUES ($1, $2, $3, $4, $5, $6, $7)`, boutID, k.Period, k.Jam, teamID, f.Position, f.SkaterID, f.NotOnTrack); err != nil {
			return err
		}
	}
	return nil
}

func (t txn) UpsertPenalty(ctx context.Context, boutID string, p store.Penalty) error {
	return t.exec(ctx, `INSERT INTO penalties (bout_id, penalty_id, period_no, jam_no, team_id, skater_id, code, served, fo_exp)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		ON CONFLICT (bout_id, penalty_id) DO UPDATE SET period_no = EXCLUDED.period_no, jam_no = EXCLUDED.jam_no, team_id = EXCLUDED.team_id,
			skater_id = EXCLUDED.skater_id, code = EXCLUDED.code, served = EXCLUDED.served, fo_exp = EXCLUDED.fo_exp`,
		boutID, p.ID, p.Period, p.Jam, p.TeamID, p.SkaterID, p.Code, p.Served, p.FoExp)
}

func (t txn) DeletePenalty(ctx context.Context, boutID, penaltyID string) error {
	return t.exec(ctx, `DELETE FROM penalties WHERE bout_id = $1 AND penalty_id = $2`, boutID, penaltyID)
}

func (t txn) UpsertTimeout(ctx context.Context, boutID string, to store.Timeout) error {
	return t.exec(ctx, `INSERT INTO timeouts (bout_id, timeout_id, period_no, jam_no, owner_type, is_review, review_retained)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		ON CONFLICT (bout_id, timeout_id) DO UPDATE SET period_no = EXCLUDED.period_no, jam_no = EXCLUDED.jam_no,
			owner_type = EXCLUDED.owner_type, is_review = EXCLUDED.is_review, review_retained = EXCLUDED.review_retained`,
		boutID, to.ID, to.Period, to.Jam, to.OwnerType, to.IsReview, to.ReviewRetained)
}

func (t txn) DeleteTimeout(ctx context.Context, boutID, timeoutID string) error {
	return t.exec(ctx, `DELETE FROM timeouts WHERE bout_id = $1 AND timeout_id = $2`, boutID, timeoutID)
}

func (t txn) UpsertBoxTrip(ctx context.Context, boutID string, b store.BoxTrip) error {
	return t.exec(ctx, `INSERT INTO box_trips (bout_id, box_trip_id, period_no, start_jam_no, end_jam_no, team_id, skater_id, is_current,
			clock_running, base_ms, started_at_server_ms, detail_json)
		VALUES ($1, $2, $3, $4, NULLIF($5, 0), $6, $7, $8, $9, $10, $11, $12)
		ON CONFLICT (bout_id, box_trip_id) DO UPDATE SET period_no = EXCLUDED.period_no, start_jam_no = EXCLUDED.start_jam_no,
			end_jam_no = EXCLUDED.end_jam_no, team_id = EXCLUDED.team_id, skater_id = EXCLUDED.skater_id, is_current = EXCLUDED.is_current,
			clock_running = EXCLUDED.clock_running, base_ms = EXCLUDED.base_ms, started_at_server_ms = EXCLUDED.started_at_server_ms,
			detail_json = EXCLUDED.detail_json`,
		boutID, b.ID, b.Period, b.StartJam, b.EndJam, b.TeamID, b.SkaterID, b.IsCurrent, b.ClockRunning, b.BaseMs, b.StartedAtServerMs, b.DetailJSON)
}

func (t txn) DeleteBoxTrip(ctx context.Context, boutID, boxTripID string) error {
	return t.exec(ctx, `DELETE FROM box_trips WHERE bout_id = $1 AND box_trip_id = $2`, boutID, boxTripID)
}

const sponsorColumns = `owner_id, sponsor_id, name, tier, asset_key, COALESCE(click_url, ''), display_ms, active`

func scanSponsor(row pgx.Row) (store.Sponsor, error) {
	var s store.Sponsor
	return s, notFound(row.Scan(&s.OwnerID, &s.SponsorID, &s.Name, &s.Tier, &s.AssetKey, &s.ClickURL, &s.DisplayMs, &s.Active))
}

func (t txn) UpsertSponsor(ctx context.Context, s store.Sponsor) error {
	return t.exec(ctx, `INSERT INTO sponsors (owner_id, sponsor_id, name, tier, asset_key, click_url, display_ms, active)
		VALUES ($1, $2, $3, $4, $5, NULLIF($6, ''), $7, $8)
		ON CONFLICT (owner_id, sponsor_id) DO UPDATE SET name = EXCLUDED.name, tier = EXCLUDED.tier, asset_key = EXCLUDED.asset_key,
			click_url = EXCLUDED.click_url, display_ms = EXCLUDED.display_ms, active = EXCLUDED.active`,
		s.OwnerID, s.SponsorID, s.Name, s.Tier, s.AssetKey, s.ClickURL, s.DisplayMs, s.Active)
}

func (t txn) Sponsor(ctx context.Context, ownerID, sponsorID string) (store.Sponsor, error) {
	return scanSponsor(t.tx.QueryRow(ctx, `SELECT `+sponsorColumns+` FROM sponsors WHERE owner_id = $1 AND sponsor_id = $2`, ownerID, sponsorID))
}

func (t txn) DeleteSponsor(ctx context.Context, ownerID, sponsorID string) error {
	if err := t.exec(ctx, `DELETE FROM bout_sponsors WHERE owner_id = $1 AND sponsor_id = $2`, ownerID, sponsorID); err != nil {
		return err
	}
	return t.exec(ctx, `DELETE FROM sponsors WHERE owner_id = $1 AND sponsor_id = $2`, ownerID, sponsorID)
}

func (t txn) SponsorsByOwner(ctx context.Context, ownerID string) ([]store.Sponsor, error) {
	rows, err := t.tx.Query(ctx, `SELECT `+sponsorColumns+` FROM sponsors WHERE owner_id = $1 ORDER BY name, sponsor_id`, ownerID)
	return collect(rows, err, scanSponsor)
}

func (t txn) ReplaceBoutSponsors(ctx context.Context, boutID, ownerID string, sponsorIDs []string) error {
	if err := t.exec(ctx, `DELETE FROM bout_sponsors WHERE bout_id = $1`, boutID); err != nil {
		return err
	}
	for i, id := range sponsorIDs {
		if err := t.exec(ctx, `INSERT INTO bout_sponsors (bout_id, owner_id, sponsor_id, sort_order) VALUES ($1, $2, $3, $4)`,
			boutID, ownerID, id, i); err != nil {
			return err
		}
	}
	return nil
}

func (t txn) BoutSponsorIDs(ctx context.Context, boutID string) ([]string, error) {
	rows, err := t.tx.Query(ctx, `SELECT sponsor_id FROM bout_sponsors WHERE bout_id = $1 ORDER BY sort_order, sponsor_id`, boutID)
	return collect(rows, err, func(r pgx.Row) (string, error) {
		var id string
		return id, r.Scan(&id)
	})
}

func (t txn) BoutSponsorIDsFor(ctx context.Context, boutIDs []string) (map[string][]string, error) {
	out := make(map[string][]string, len(boutIDs))
	if len(boutIDs) == 0 {
		return out, nil
	}
	rows, err := t.tx.Query(ctx, `SELECT bout_id, sponsor_id FROM bout_sponsors WHERE bout_id = ANY($1) ORDER BY bout_id, sort_order, sponsor_id`, boutIDs)
	pairs, err := collect(rows, err, func(r pgx.Row) ([2]string, error) {
		var p [2]string
		return p, r.Scan(&p[0], &p[1])
	})
	for _, p := range pairs {
		out[p[0]] = append(out[p[0]], p[1])
	}
	return out, err
}

func (t txn) BoutSponsors(ctx context.Context, boutID string) ([]store.Sponsor, error) {
	rows, err := t.tx.Query(ctx, `SELECT s.owner_id, s.sponsor_id, s.name, s.tier, s.asset_key, COALESCE(s.click_url, ''), s.display_ms, s.active
		FROM bout_sponsors bs JOIN sponsors s ON s.owner_id = bs.owner_id AND s.sponsor_id = bs.sponsor_id
		WHERE bs.bout_id = $1 AND s.active ORDER BY bs.sort_order, s.sponsor_id`, boutID)
	return collect(rows, err, scanSponsor)
}

func (t txn) UpsertStatsbookExport(ctx context.Context, e store.StatsbookExport) error {
	return t.exec(ctx, `INSERT INTO statsbook_exports (bout_id, status, s3_key, updated_at) VALUES ($1, $2, NULLIF($3, ''), NOW())
		ON CONFLICT (bout_id) DO UPDATE SET status = EXCLUDED.status, s3_key = EXCLUDED.s3_key, updated_at = EXCLUDED.updated_at`,
		e.BoutID, e.Status, e.S3Key)
}

func (t txn) FinishStatsbookExport(ctx context.Context, e store.StatsbookExport, requestID string) error {
	return t.exec(ctx, `UPDATE statsbook_exports SET status = $2, s3_key = NULLIF($3, ''), updated_at = NOW()
		WHERE bout_id = $1 AND status = 'queued' AND COALESCE(s3_key, '') = $4`, e.BoutID, e.Status, e.S3Key, requestID)
}

func (t txn) SaveStatsbookTemplate(ctx context.Context, userID, s3Key string) error {
	return t.exec(ctx, `INSERT INTO user_statsbook_templates (user_id, s3_key) VALUES ($1, $2)
		ON CONFLICT (user_id) DO UPDATE SET s3_key = EXCLUDED.s3_key`, userID, s3Key)
}

func (t txn) HasStatsbookTemplate(ctx context.Context, userID string) (bool, error) {
	var exists bool
	err := t.tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM user_statsbook_templates WHERE user_id = $1)`, userID).Scan(&exists)
	return exists, err
}

func (t txn) StatsbookTemplateKey(ctx context.Context, userID string) (string, error) {
	var s3Key string
	err := t.tx.QueryRow(ctx, `SELECT s3_key FROM user_statsbook_templates WHERE user_id = $1`, userID).Scan(&s3Key)
	return s3Key, notFound(err)
}

func (t txn) DeleteStatsbookTemplate(ctx context.Context, userID string) error {
	return t.exec(ctx, `DELETE FROM user_statsbook_templates WHERE user_id = $1`, userID)
}

func (t txn) UserKeybindings(ctx context.Context, userID string) (store.UserKeybindings, error) {
	k := store.UserKeybindings{UserID: userID}
	err := t.tx.QueryRow(ctx, `SELECT bindings_json, updated_at FROM user_keybindings WHERE user_id = $1`, userID).
		Scan(&k.BindingsJSON, &k.UpdatedAt)
	return k, notFound(err)
}

func (t txn) UpsertUserKeybindings(ctx context.Context, userID, bindingsJSON string) error {
	return t.exec(ctx, `INSERT INTO user_keybindings (user_id, bindings_json, updated_at) VALUES ($1, $2, NOW())
		ON CONFLICT (user_id) DO UPDATE SET bindings_json = EXCLUDED.bindings_json, updated_at = EXCLUDED.updated_at`,
		userID, bindingsJSON)
}

func (t txn) StatsbookExport(ctx context.Context, boutID string) (store.StatsbookExport, error) {
	var e store.StatsbookExport
	err := t.tx.QueryRow(ctx, `SELECT bout_id, status, COALESCE(s3_key, ''), updated_at FROM statsbook_exports WHERE bout_id = $1`, boutID).
		Scan(&e.BoutID, &e.Status, &e.S3Key, &e.UpdatedAt)
	return e, notFound(err)
}

func (t txn) UpsertCoachPlan(ctx context.Context, p store.CoachPlan) error {
	return t.exec(ctx, `INSERT INTO bout_coach_plans (bout_id, side, target_period, target_jam, jammer_id, pivot_id, blockers_json, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, NOW())
		ON CONFLICT (bout_id, side) DO UPDATE SET
			target_period = EXCLUDED.target_period,
			target_jam = EXCLUDED.target_jam,
			jammer_id = EXCLUDED.jammer_id,
			pivot_id = EXCLUDED.pivot_id,
			blockers_json = EXCLUDED.blockers_json,
			updated_at = EXCLUDED.updated_at`,
		p.BoutID, p.Side, p.TargetPeriod, p.TargetJam, p.JammerID, p.PivotID, p.BlockersJSON)
}

func (t txn) CoachPlan(ctx context.Context, boutID, side string) (store.CoachPlan, error) {
	var p store.CoachPlan
	err := t.tx.QueryRow(ctx, `SELECT bout_id, side, target_period, target_jam, jammer_id, pivot_id, blockers_json, updated_at
		FROM bout_coach_plans WHERE bout_id = $1 AND side = $2`, boutID, side).
		Scan(&p.BoutID, &p.Side, &p.TargetPeriod, &p.TargetJam, &p.JammerID, &p.PivotID, &p.BlockersJSON, &p.UpdatedAt)
	return p, notFound(err)
}

func (t txn) UpsertBoutCoHNSO(ctx context.Context, c store.BoutCoHNSO) error {
	return t.exec(ctx, `INSERT INTO bout_co_hnsos (bout_id, user_id, email, added_by, created_at)
		VALUES ($1, $2, $3, $4, NOW())
		ON CONFLICT (bout_id, user_id) DO UPDATE SET email = EXCLUDED.email`,
		c.BoutID, c.UserID, c.Email, c.AddedBy)
}

func (t txn) DeleteBoutCoHNSO(ctx context.Context, boutID, userID string) error {
	return t.exec(ctx, `DELETE FROM bout_co_hnsos WHERE bout_id = $1 AND user_id = $2`, boutID, userID)
}

func (t txn) BoutCoHNSOs(ctx context.Context, boutID string) ([]store.BoutCoHNSO, error) {
	rows, err := t.tx.Query(ctx, `SELECT bout_id, user_id, email, added_by, created_at
		FROM bout_co_hnsos WHERE bout_id = $1 ORDER BY created_at, user_id`, boutID)
	return collect(rows, err, func(r pgx.Row) (store.BoutCoHNSO, error) {
		var c store.BoutCoHNSO
		return c, r.Scan(&c.BoutID, &c.UserID, &c.Email, &c.AddedBy, &c.CreatedAt)
	})
}

func (t txn) IsBoutCoHNSO(ctx context.Context, boutID, userID string) (bool, error) {
	var exists int
	err := t.tx.QueryRow(ctx, `SELECT 1 FROM bout_co_hnsos WHERE bout_id = $1 AND user_id = $2`, boutID, userID).Scan(&exists)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

func (t txn) BoutsByCoHNSO(ctx context.Context, userID string) ([]store.Bout, error) {
	rows, err := t.tx.Query(ctx, `SELECT `+boutColumns+` FROM bouts
		WHERE bout_id IN (SELECT bout_id FROM bout_co_hnsos WHERE user_id = $1)
		ORDER BY created_at DESC, bout_id LIMIT 200`, userID)
	return collect(rows, err, scanBout)
}

func (t txn) UpdateUsername(ctx context.Context, userID, username string) error {
	if err := t.exec(ctx, `UPDATE users SET email = $2 WHERE user_id = $1`, userID, username); err != nil {
		return err
	}
	return t.exec(ctx, `UPDATE bout_co_hnsos SET email = $2 WHERE user_id = $1`, userID, username)
}

func (t txn) UpdateUserPassword(ctx context.Context, userID, passwordHash string) error {
	return t.exec(ctx, `UPDATE users SET password_hash = $2 WHERE user_id = $1`, userID, passwordHash)
}

func (t txn) DeleteUser(ctx context.Context, userID string) error {
	teams, err := t.TeamsByOwner(ctx, userID)
	if err != nil {
		return err
	}
	for _, team := range teams {
		if err := t.exec(ctx, `DELETE FROM skaters WHERE team_id = $1`, team.ID); err != nil {
			return err
		}
	}
	for _, stmt := range []string{
		`DELETE FROM teams WHERE owner_id = $1`,
		`DELETE FROM bout_sponsors WHERE owner_id = $1`,
		`DELETE FROM sponsors WHERE owner_id = $1`,
		`DELETE FROM bout_co_hnsos WHERE user_id = $1`,
		`UPDATE bout_co_hnsos SET added_by = '' WHERE added_by = $1`,
		`DELETE FROM user_statsbook_templates WHERE user_id = $1`,
		`DELETE FROM user_keybindings WHERE user_id = $1`,
		`DELETE FROM user_passkeys WHERE user_id = $1`,
		`DELETE FROM webauthn_challenges WHERE user_id = $1`,
		`DELETE FROM user_recovery_codes WHERE user_id = $1`,
		`DELETE FROM users WHERE user_id = $1`,
	} {
		if err := t.exec(ctx, stmt, userID); err != nil {
			return err
		}
	}
	return nil
}

func scanPasskey(row pgx.Row) (store.UserPasskey, error) {
	var p store.UserPasskey
	var signCount int64
	err := row.Scan(&p.CredentialID, &p.UserID, &p.Name, &p.AAGUID, &p.CredentialJSON, &signCount, &p.CreatedAt, &p.LastUsedAt)
	if err != nil {
		return p, notFound(err)
	}
	if signCount > 0 {
		p.SignCount = uint32(signCount)
	}
	return p, nil
}

func (t txn) InsertPasskey(ctx context.Context, p store.UserPasskey) error {
	return t.exec(ctx, `INSERT INTO user_passkeys (credential_id, user_id, name, aaguid, credential_json, sign_count, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)`,
		p.CredentialID, p.UserID, p.Name, p.AAGUID, p.CredentialJSON, int64(p.SignCount), p.CreatedAt)
}

func (t txn) PasskeyByID(ctx context.Context, credentialID string) (store.UserPasskey, error) {
	return scanPasskey(t.tx.QueryRow(ctx, `SELECT credential_id, user_id, name, aaguid, credential_json, sign_count, created_at, last_used_at
		FROM user_passkeys WHERE credential_id = $1`, credentialID))
}

func (t txn) PasskeysByUser(ctx context.Context, userID string) ([]store.UserPasskey, error) {
	rows, err := t.tx.Query(ctx, `SELECT credential_id, user_id, name, aaguid, credential_json, sign_count, created_at, last_used_at
		FROM user_passkeys WHERE user_id = $1 ORDER BY created_at, credential_id`, userID)
	return collect(rows, err, scanPasskey)
}

func (t txn) UpdatePasskeyUsage(ctx context.Context, credentialID, credentialJSON string, signCount uint32, lastUsedAt time.Time) error {
	return t.exec(ctx, `UPDATE user_passkeys SET credential_json = $2, sign_count = $3, last_used_at = $4 WHERE credential_id = $1`,
		credentialID, credentialJSON, int64(signCount), lastUsedAt)
}

func (t txn) RenamePasskey(ctx context.Context, userID, credentialID, name string) (bool, error) {
	tag, err := t.tx.Exec(ctx, `UPDATE user_passkeys SET name = $3 WHERE user_id = $1 AND credential_id = $2`, userID, credentialID, name)
	return tag.RowsAffected() > 0, err
}

func (t txn) DeletePasskey(ctx context.Context, userID, credentialID string) (bool, error) {
	tag, err := t.tx.Exec(ctx, `DELETE FROM user_passkeys WHERE user_id = $1 AND credential_id = $2`, userID, credentialID)
	return tag.RowsAffected() > 0, err
}

func (t txn) InsertWebAuthnChallenge(ctx context.Context, c store.WebAuthnChallenge, now time.Time) error {
	if err := t.exec(ctx, `DELETE FROM webauthn_challenges WHERE challenge_id IN (
		SELECT challenge_id FROM webauthn_challenges WHERE expires_at < $1 LIMIT 50
	)`, now); err != nil {
		return err
	}
	return t.exec(ctx, `INSERT INTO webauthn_challenges (challenge_id, purpose, user_id, session_json, expires_at)
		VALUES ($1, $2, $3, $4, $5)`,
		c.ChallengeID, c.Purpose, c.UserID, c.SessionJSON, c.ExpiresAt)
}

func (t txn) ConsumeWebAuthnChallenge(ctx context.Context, challengeID, purpose string) (store.WebAuthnChallenge, error) {
	var c store.WebAuthnChallenge
	err := t.tx.QueryRow(ctx, `SELECT challenge_id, purpose, user_id, session_json, expires_at
		FROM webauthn_challenges WHERE challenge_id = $1 AND purpose = $2 FOR UPDATE`, challengeID, purpose).
		Scan(&c.ChallengeID, &c.Purpose, &c.UserID, &c.SessionJSON, &c.ExpiresAt)
	if err != nil {
		return c, notFound(err)
	}
	tag, err := t.tx.Exec(ctx, `DELETE FROM webauthn_challenges WHERE challenge_id = $1`, challengeID)
	if err != nil {
		return c, err
	}
	if tag.RowsAffected() == 0 {
		return store.WebAuthnChallenge{}, store.ErrNotFound
	}
	return c, nil
}

func (t txn) ReplaceRecoveryCodes(ctx context.Context, userID string, codeHashes []string, createdAt time.Time) error {
	if err := t.exec(ctx, `DELETE FROM user_recovery_codes WHERE user_id = $1`, userID); err != nil {
		return err
	}
	for _, h := range codeHashes {
		if err := t.exec(ctx, `INSERT INTO user_recovery_codes (user_id, code_hash, created_at) VALUES ($1, $2, $3)`,
			userID, h, createdAt); err != nil {
			return err
		}
	}
	return nil
}

func (t txn) CountRecoveryCodes(ctx context.Context, userID string) (int, error) {
	var n int
	err := t.tx.QueryRow(ctx, `SELECT COUNT(*) FROM user_recovery_codes WHERE user_id = $1`, userID).Scan(&n)
	return n, err
}

func (t txn) HasRecoveryCode(ctx context.Context, userID, codeHash string) (bool, error) {
	var n int
	err := t.tx.QueryRow(ctx, `SELECT COUNT(*) FROM user_recovery_codes WHERE user_id = $1 AND code_hash = $2`, userID, codeHash).Scan(&n)
	return n > 0, err
}

func (t txn) ConsumeRecoveryCode(ctx context.Context, userID, codeHash string) (bool, error) {
	tag, err := t.tx.Exec(ctx, `DELETE FROM user_recovery_codes WHERE user_id = $1 AND code_hash = $2`, userID, codeHash)
	return tag.RowsAffected() > 0, err
}
