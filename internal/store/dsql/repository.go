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

// Sixteen full-jitter attempts (8 ms doubling to a 512 ms cap) drain a dozen NSOs serialized on one bout row, which
// the contract test showed twelve attempts could not, while capping total backoff near 5 s inside API Gateway's 30 s timeout.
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

func IsSerializationFailure(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "40001"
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

const boutColumns = `bout_id, short_code, COALESCE(tournament_id, ''), league_id, sanctioning_body, ruleset_id, ruleset_json, status`

func scanBout(row pgx.Row) (store.Bout, error) {
	var b store.Bout
	err := row.Scan(&b.ID, &b.ShortCode, &b.TournamentID, &b.LeagueID, &b.SanctioningBody, &b.RulesetID, &b.RulesetJSON, &b.Status)
	return b, notFound(err)
}

func (t txn) InsertBout(ctx context.Context, b store.Bout) error {
	_, err := t.tx.Exec(ctx, `INSERT INTO bouts (bout_id, short_code, tournament_id, league_id, sanctioning_body, ruleset_id, ruleset_json, status)
		VALUES ($1, $2, NULLIF($3, ''), $4, $5, $6, $7, $8)`,
		b.ID, b.ShortCode, b.TournamentID, b.LeagueID, b.SanctioningBody, b.RulesetID, b.RulesetJSON, b.Status)
	return err
}

func (t txn) GetBout(ctx context.Context, boutID string) (store.Bout, error) {
	return scanBout(t.tx.QueryRow(ctx, `SELECT `+boutColumns+` FROM bouts WHERE bout_id = $1`, boutID))
}

func (t txn) GetBoutByShortCode(ctx context.Context, shortCode string) (store.Bout, error) {
	return scanBout(t.tx.QueryRow(ctx, `SELECT `+boutColumns+` FROM bouts WHERE short_code = $1`, shortCode))
}

func (t txn) LockBout(ctx context.Context, boutID string) (store.Bout, error) {
	return scanBout(t.tx.QueryRow(ctx, `SELECT `+boutColumns+` FROM bouts WHERE bout_id = $1 FOR UPDATE`, boutID))
}

func (t txn) UpdateBoutSummary(ctx context.Context, boutID string, s store.BoutSummary) error {
	_, err := t.tx.Exec(ctx, `UPDATE bouts SET status = $2, current_period = $3, current_jam = $4, in_jam = $5, in_overtime = $6, in_sudden_score = $7
		WHERE bout_id = $1`, boutID, s.Status, s.CurrentPeriod, s.CurrentJam, s.InJam, s.InOvertime, s.InSuddenScore)
	return err
}

const roleLockColumns = `bout_id, role, device_id, official_name, status, lease_epoch`

func scanRoleLock(row pgx.Row) (store.RoleLock, error) {
	var l store.RoleLock
	err := row.Scan(&l.BoutID, &l.Role, &l.DeviceID, &l.OfficialName, &l.Status, &l.LeaseEpoch)
	return l, err
}

func (t txn) RoleLockForUpdate(ctx context.Context, boutID, role, deviceID string) (store.RoleLock, error) {
	lock, err := scanRoleLock(t.tx.QueryRow(ctx, `SELECT `+roleLockColumns+` FROM bout_role_locks
		WHERE bout_id = $1 AND role = $2 AND device_id = $3 FOR UPDATE`, boutID, role, deviceID))
	return lock, notFound(err)
}

func (t txn) RoleLocksForUpdate(ctx context.Context, boutID, role string) ([]store.RoleLock, error) {
	rows, err := t.tx.Query(ctx, `SELECT `+roleLockColumns+` FROM bout_role_locks
		WHERE bout_id = $1 AND role = $2 ORDER BY device_id FOR UPDATE`, boutID, role)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (store.RoleLock, error) { return scanRoleLock(row) })
}

func (t txn) UpsertRoleLock(ctx context.Context, l store.RoleLock) error {
	_, err := t.tx.Exec(ctx, `INSERT INTO bout_role_locks (bout_id, role, device_id, official_name, status, lease_epoch, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, NOW())
		ON CONFLICT (bout_id, role, device_id) DO UPDATE SET official_name = EXCLUDED.official_name, status = EXCLUDED.status,
			lease_epoch = EXCLUDED.lease_epoch, updated_at = EXCLUDED.updated_at`,
		l.BoutID, l.Role, l.DeviceID, l.OfficialName, l.Status, l.LeaseEpoch)
	return err
}

func (t txn) Events(ctx context.Context, boutID string) ([]store.Event, error) {
	rows, err := t.tx.Query(ctx, `SELECT bout_id, seq, actor_name, actor_role, event_type, payload_json FROM bout_events
		WHERE bout_id = $1 ORDER BY seq`, boutID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (store.Event, error) {
		var e store.Event
		err := row.Scan(&e.BoutID, &e.Seq, &e.ActorName, &e.ActorRole, &e.EventType, &e.PayloadJSON)
		return e, err
	})
}

func (t txn) InsertEvent(ctx context.Context, e store.Event) error {
	_, err := t.tx.Exec(ctx, `INSERT INTO bout_events (bout_id, seq, actor_name, actor_role, event_type, payload_json)
		VALUES ($1, $2, $3, $4, $5, $6)`, e.BoutID, e.Seq, e.ActorName, e.ActorRole, e.EventType, e.PayloadJSON)
	return err
}

func (t txn) Idempotency(ctx context.Context, boutID, key string) (store.IdempotencyRecord, bool, error) {
	rec := store.IdempotencyRecord{Key: key}
	err := t.tx.QueryRow(ctx, `SELECT request_hash, seq, response_json FROM bout_idempotency_keys
		WHERE bout_id = $1 AND idempotency_key = $2`, boutID, key).Scan(&rec.RequestHash, &rec.Seq, &rec.ResponseJSON)
	if errors.Is(err, pgx.ErrNoRows) {
		return store.IdempotencyRecord{}, false, nil
	}
	return rec, err == nil, err
}

func (t txn) InsertIdempotency(ctx context.Context, boutID string, rec store.IdempotencyRecord) error {
	_, err := t.tx.Exec(ctx, `INSERT INTO bout_idempotency_keys (bout_id, idempotency_key, request_hash, seq, response_json)
		VALUES ($1, $2, $3, $4, $5)`, boutID, rec.Key, rec.RequestHash, rec.Seq, rec.ResponseJSON)
	return err
}

func (t txn) UpsertClocks(ctx context.Context, boutID string, clocks []store.Clock) error {
	for _, c := range clocks {
		_, err := t.tx.Exec(ctx, `INSERT INTO bout_clocks (bout_id, clock_type, running, base_ms, started_at_server_ms, max_ms, count_down)
			VALUES ($1, $2, $3, $4, $5, $6, $7)
			ON CONFLICT (bout_id, clock_type) DO UPDATE SET running = EXCLUDED.running, base_ms = EXCLUDED.base_ms,
				started_at_server_ms = EXCLUDED.started_at_server_ms, max_ms = EXCLUDED.max_ms, count_down = EXCLUDED.count_down`,
			boutID, c.Type, c.Running, c.BaseMs, c.StartedAtServerMs, c.MaxMs, c.CountDown)
		if err != nil {
			return err
		}
	}
	return nil
}

func (t txn) ReplaceScoringTrips(ctx context.Context, boutID string, period, jam int, teamID string, trips []store.ScoringTrip) error {
	if _, err := t.tx.Exec(ctx, `DELETE FROM scoring_trips WHERE bout_id = $1 AND period_no = $2 AND jam_no = $3 AND team_id = $4`,
		boutID, period, jam, teamID); err != nil {
		return err
	}
	for _, trip := range trips {
		if _, err := t.tx.Exec(ctx, `INSERT INTO scoring_trips (bout_id, period_no, jam_no, team_id, trip_no, points, after_sp)
			VALUES ($1, $2, $3, $4, $5, $6, $7)`, boutID, period, jam, teamID, trip.TripNo, trip.Points, trip.AfterSP); err != nil {
			return err
		}
	}
	return nil
}

func (t txn) UpsertBoxTrip(ctx context.Context, boutID string, b store.BoxTrip) error {
	_, err := t.tx.Exec(ctx, `INSERT INTO box_trips (bout_id, box_trip_id, team_id, skater_id, is_current, clock_running, base_ms, started_at_server_ms)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		ON CONFLICT (bout_id, box_trip_id) DO UPDATE SET team_id = EXCLUDED.team_id, skater_id = EXCLUDED.skater_id,
			is_current = EXCLUDED.is_current, clock_running = EXCLUDED.clock_running, base_ms = EXCLUDED.base_ms,
			started_at_server_ms = EXCLUDED.started_at_server_ms`,
		boutID, b.ID, b.TeamID, b.SkaterID, b.IsCurrent, b.ClockRunning, b.BaseMs, b.StartedAtServerMs)
	return err
}

func (t txn) ActiveSponsors(ctx context.Context, leagueID, boutID, tournamentID string) ([]store.Sponsor, error) {
	rows, err := t.tx.Query(ctx, `SELECT s.sponsor_id, s.name, s.tier, s.asset_key, COALESCE(s.click_url, ''), s.display_ms
		FROM bout_sponsors bs JOIN sponsors s ON s.league_id = $1 AND s.sponsor_id = bs.sponsor_id
		WHERE bs.scope_id IN ($2, NULLIF($3, '')) AND s.active
		ORDER BY bs.sort_order, s.sponsor_id`, leagueID, boutID, tournamentID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (store.Sponsor, error) {
		var s store.Sponsor
		err := row.Scan(&s.SponsorID, &s.Name, &s.Tier, &s.AssetKey, &s.ClickURL, &s.DisplayMs)
		return s, err
	})
}
