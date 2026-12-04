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

const boutColumns = `bout_id, short_code, league_id, sanctioning_body, ruleset_id, ruleset_json, status, COALESCE(join_pin_hash, '')`

func scanBout(row pgx.Row) (store.Bout, error) {
	var b store.Bout
	err := row.Scan(&b.ID, &b.ShortCode, &b.LeagueID, &b.SanctioningBody, &b.RulesetID, &b.RulesetJSON, &b.Status, &b.JoinPINHash)
	return b, notFound(err)
}

func (t txn) InsertBout(ctx context.Context, b store.Bout) error {
	_, err := t.tx.Exec(ctx, `INSERT INTO bouts (bout_id, short_code, league_id, sanctioning_body, ruleset_id, ruleset_json, status, join_pin_hash)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
		b.ID, b.ShortCode, b.LeagueID, b.SanctioningBody, b.RulesetID, b.RulesetJSON, b.Status, b.JoinPINHash)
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

func collectRoleLocks(rows pgx.Rows, err error) ([]store.RoleLock, error) {
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (store.RoleLock, error) { return scanRoleLock(row) })
}

func (t txn) RoleLock(ctx context.Context, boutID, role, deviceID string) (store.RoleLock, error) {
	lock, err := scanRoleLock(t.tx.QueryRow(ctx, `SELECT `+roleLockColumns+` FROM bout_role_locks
		WHERE bout_id = $1 AND role = $2 AND device_id = $3`, boutID, role, deviceID))
	return lock, notFound(err)
}

func (t txn) RoleLocks(ctx context.Context, boutID string) ([]store.RoleLock, error) {
	return collectRoleLocks(t.tx.Query(ctx, `SELECT `+roleLockColumns+` FROM bout_role_locks
		WHERE bout_id = $1 ORDER BY role, device_id`, boutID))
}

func (t txn) RoleLockForUpdate(ctx context.Context, boutID, role, deviceID string) (store.RoleLock, error) {
	lock, err := scanRoleLock(t.tx.QueryRow(ctx, `SELECT `+roleLockColumns+` FROM bout_role_locks
		WHERE bout_id = $1 AND role = $2 AND device_id = $3 FOR UPDATE`, boutID, role, deviceID))
	return lock, notFound(err)
}

func (t txn) RoleLocksForUpdate(ctx context.Context, boutID, role string) ([]store.RoleLock, error) {
	return collectRoleLocks(t.tx.Query(ctx, `SELECT `+roleLockColumns+` FROM bout_role_locks
		WHERE bout_id = $1 AND role = $2 ORDER BY device_id FOR UPDATE`, boutID, role))
}

func (t txn) UpsertRoleLock(ctx context.Context, l store.RoleLock) error {
	_, err := t.tx.Exec(ctx, `INSERT INTO bout_role_locks (bout_id, role, device_id, official_name, status, lease_epoch, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, NOW())
		ON CONFLICT (bout_id, role, device_id) DO UPDATE SET official_name = EXCLUDED.official_name, status = EXCLUDED.status,
			lease_epoch = EXCLUDED.lease_epoch, updated_at = EXCLUDED.updated_at`,
		l.BoutID, l.Role, l.DeviceID, l.OfficialName, l.Status, l.LeaseEpoch)
	return err
}

func (t txn) Events(ctx context.Context, boutID string, fromSeq, toSeq int64) ([]store.Event, error) {
	rows, err := t.tx.Query(ctx, `SELECT bout_id, seq, actor_name, actor_role, event_type, payload_json FROM bout_events
		WHERE bout_id = $1 AND seq >= $2 AND seq <= $3 ORDER BY seq`, boutID, fromSeq, toSeq)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (store.Event, error) {
		var e store.Event
		err := row.Scan(&e.BoutID, &e.Seq, &e.ActorName, &e.ActorRole, &e.EventType, &e.PayloadJSON)
		return e, err
	})
}

func (t txn) LatestSeq(ctx context.Context, boutID string) (int64, error) {
	var seq int64
	err := t.tx.QueryRow(ctx, `SELECT COALESCE(MAX(seq), 0) FROM bout_events WHERE bout_id = $1`, boutID).Scan(&seq)
	return seq, err
}

func (t txn) InsertEvent(ctx context.Context, e store.Event) error {
	_, err := t.tx.Exec(ctx, `INSERT INTO bout_events (bout_id, seq, actor_name, actor_role, event_type, payload_json)
		VALUES ($1, $2, $3, $4, $5, $6)`, e.BoutID, e.Seq, e.ActorName, e.ActorRole, e.EventType, e.PayloadJSON)
	return err
}

func (t txn) LatestSnapshot(ctx context.Context, boutID string, maxSeq int64) (store.Snapshot, bool, error) {
	var s store.Snapshot
	err := t.tx.QueryRow(ctx, `SELECT snapshot_seq, clocks_json, jam_state_json FROM bout_clock_snapshots
		WHERE bout_id = $1 AND snapshot_seq <= $2 ORDER BY snapshot_seq DESC LIMIT 1`, boutID, maxSeq).Scan(&s.Seq, &s.ClocksJSON, &s.EngineJSON)
	if errors.Is(err, pgx.ErrNoRows) {
		return store.Snapshot{}, false, nil
	}
	return s, err == nil, err
}

func (t txn) InsertSnapshot(ctx context.Context, boutID string, s store.Snapshot) error {
	_, err := t.tx.Exec(ctx, `INSERT INTO bout_clock_snapshots (bout_id, snapshot_seq, clocks_json, jam_state_json)
		VALUES ($1, $2, $3, $4) ON CONFLICT (bout_id, snapshot_seq) DO NOTHING`, boutID, s.Seq, s.ClocksJSON, s.EngineJSON)
	return err
}

func (t txn) Idempotency(ctx context.Context, boutID, actorRole, key string) (store.IdempotencyRecord, bool, error) {
	rec := store.IdempotencyRecord{ActorRole: actorRole, Key: key}
	err := t.tx.QueryRow(ctx, `SELECT request_hash, seq, response_json, expires_at FROM command_idempotency_keys
		WHERE bout_id = $1 AND actor_role = $2 AND idempotency_key = $3`, boutID, actorRole, key).
		Scan(&rec.RequestHash, &rec.Seq, &rec.ResponseJSON, &rec.ExpiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return store.IdempotencyRecord{}, false, nil
	}
	return rec, err == nil, err
}

// Upsert lets an expired key be reused in place instead of waiting for the pruner.
func (t txn) UpsertIdempotency(ctx context.Context, boutID string, rec store.IdempotencyRecord) error {
	_, err := t.tx.Exec(ctx, `INSERT INTO command_idempotency_keys (bout_id, actor_role, idempotency_key, request_hash, seq, response_json, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		ON CONFLICT (bout_id, actor_role, idempotency_key) DO UPDATE SET request_hash = EXCLUDED.request_hash, seq = EXCLUDED.seq,
			response_json = EXCLUDED.response_json, created_at = NOW(), expires_at = EXCLUDED.expires_at`,
		boutID, rec.ActorRole, rec.Key, rec.RequestHash, rec.Seq, rec.ResponseJSON, rec.ExpiresAt)
	return err
}

// The LIMIT keeps each prune transaction under Aurora DSQL's per-transaction row cap.
func (t txn) DeleteExpiredIdempotency(ctx context.Context, before time.Time, limit int) (int64, error) {
	tag, err := t.tx.Exec(ctx, `DELETE FROM command_idempotency_keys WHERE (bout_id, actor_role, idempotency_key) IN (
		SELECT bout_id, actor_role, idempotency_key FROM command_idempotency_keys WHERE expires_at < $1 LIMIT $2)`, before, limit)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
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

func (t txn) UpsertJamScore(ctx context.Context, boutID string, k store.JamKey, s store.JamScore) error {
	_, err := t.tx.Exec(ctx, `INSERT INTO jam_scores (bout_id, period_no, jam_no, team_id, lead, lost, calloff, injury, no_initial,
			star_pass_trip, first_trip, immediate_scoring)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
		ON CONFLICT (bout_id, period_no, jam_no, team_id) DO UPDATE SET lead = EXCLUDED.lead, lost = EXCLUDED.lost,
			calloff = EXCLUDED.calloff, injury = EXCLUDED.injury, no_initial = EXCLUDED.no_initial, star_pass_trip = EXCLUDED.star_pass_trip,
			first_trip = EXCLUDED.first_trip, immediate_scoring = EXCLUDED.immediate_scoring`,
		boutID, k.Period, k.Jam, k.TeamID, s.Lead, s.Lost, s.Calloff, s.Injury, s.NoInitial, s.StarPassTrip, s.FirstTrip, s.ImmediateScoring)
	return err
}

func (t txn) DeleteJamScore(ctx context.Context, boutID string, k store.JamKey) error {
	_, err := t.tx.Exec(ctx, `DELETE FROM jam_scores WHERE bout_id = $1 AND period_no = $2 AND jam_no = $3 AND team_id = $4`,
		boutID, k.Period, k.Jam, k.TeamID)
	return err
}

func (t txn) ReplaceScoringTrips(ctx context.Context, boutID string, k store.JamKey, trips []store.ScoringTrip) error {
	if _, err := t.tx.Exec(ctx, `DELETE FROM scoring_trips WHERE bout_id = $1 AND period_no = $2 AND jam_no = $3 AND team_id = $4`,
		boutID, k.Period, k.Jam, k.TeamID); err != nil {
		return err
	}
	for _, trip := range trips {
		if _, err := t.tx.Exec(ctx, `INSERT INTO scoring_trips (bout_id, period_no, jam_no, team_id, trip_no, points, after_sp,
				before_star_pass, after_star_pass)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`, boutID, k.Period, k.Jam, k.TeamID, trip.TripNo,
			trip.BeforeStarPass+trip.AfterStarPass, trip.AfterSP, trip.BeforeStarPass, trip.AfterStarPass); err != nil {
			return err
		}
	}
	return nil
}

func (t txn) ReplaceFieldings(ctx context.Context, boutID string, k store.JamKey, fieldings []store.Fielding) error {
	if _, err := t.tx.Exec(ctx, `DELETE FROM fieldings WHERE bout_id = $1 AND period_no = $2 AND jam_no = $3 AND team_id = $4`,
		boutID, k.Period, k.Jam, k.TeamID); err != nil {
		return err
	}
	for _, f := range fieldings {
		if _, err := t.tx.Exec(ctx, `INSERT INTO fieldings (bout_id, period_no, jam_no, team_id, position, skater_id)
			VALUES ($1, $2, $3, $4, $5, $6)`, boutID, k.Period, k.Jam, k.TeamID, f.Position, f.SkaterID); err != nil {
			return err
		}
	}
	return nil
}

func (t txn) UpsertBoxTrip(ctx context.Context, boutID string, b store.BoxTrip) error {
	_, err := t.tx.Exec(ctx, `INSERT INTO box_trips (bout_id, box_trip_id, team_id, skater_id, is_current, clock_running, base_ms,
			started_at_server_ms, penalties, penalty_codes_json, duration_ms, shortened_to_ms, timing_stopped, in_queue, standing,
			removed_from_play, standing_beside_box, substituted_by, role, started_in_period, started_in_jam, started_between_jams,
			ended_in_period, ended_in_jam, ended_between_jams)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20, $21, $22, $23, $24, $25)
		ON CONFLICT (bout_id, box_trip_id) DO UPDATE SET team_id = EXCLUDED.team_id, skater_id = EXCLUDED.skater_id,
			is_current = EXCLUDED.is_current, clock_running = EXCLUDED.clock_running, base_ms = EXCLUDED.base_ms,
			started_at_server_ms = EXCLUDED.started_at_server_ms, penalties = EXCLUDED.penalties,
			penalty_codes_json = EXCLUDED.penalty_codes_json, duration_ms = EXCLUDED.duration_ms, shortened_to_ms = EXCLUDED.shortened_to_ms,
			timing_stopped = EXCLUDED.timing_stopped, in_queue = EXCLUDED.in_queue, standing = EXCLUDED.standing,
			removed_from_play = EXCLUDED.removed_from_play, standing_beside_box = EXCLUDED.standing_beside_box,
			substituted_by = EXCLUDED.substituted_by, role = EXCLUDED.role, started_in_period = EXCLUDED.started_in_period,
			started_in_jam = EXCLUDED.started_in_jam, started_between_jams = EXCLUDED.started_between_jams,
			ended_in_period = EXCLUDED.ended_in_period, ended_in_jam = EXCLUDED.ended_in_jam, ended_between_jams = EXCLUDED.ended_between_jams`,
		boutID, b.ID, b.TeamID, b.SkaterID, b.IsCurrent, b.ClockRunning, b.BaseMs, b.StartedAtServerMs, b.Penalties, b.PenaltyCodesJSON,
		b.DurationMs, b.ShortenedToMs, b.TimingStopped, b.InQueue, b.Standing, b.RemovedFromPlay, b.StandingBesideBox, b.SubstitutedBy,
		b.Role, b.StartedInPeriod, b.StartedInJam, b.StartedBetweenJams, b.EndedInPeriod, b.EndedInJam, b.EndedBetweenJams)
	return err
}

func (t txn) DeleteBoxTrip(ctx context.Context, boutID, boxTripID string) error {
	_, err := t.tx.Exec(ctx, `DELETE FROM box_trips WHERE bout_id = $1 AND box_trip_id = $2`, boutID, boxTripID)
	return err
}

func (t txn) UpsertSkater(ctx context.Context, boutID string, s store.Skater) error {
	_, err := t.tx.Exec(ctx, `INSERT INTO bout_skaters (bout_id, team_id, skater_id, skater_number, skater_name, is_captain, is_alternate,
			fouled_out, expelled, safety_removed, injury_sit_out, period_injuries, removed_period)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)
		ON CONFLICT (bout_id, team_id, skater_id) DO UPDATE SET skater_number = EXCLUDED.skater_number, skater_name = EXCLUDED.skater_name,
			is_captain = EXCLUDED.is_captain, is_alternate = EXCLUDED.is_alternate, fouled_out = EXCLUDED.fouled_out,
			expelled = EXCLUDED.expelled, safety_removed = EXCLUDED.safety_removed, injury_sit_out = EXCLUDED.injury_sit_out,
			period_injuries = EXCLUDED.period_injuries, removed_period = EXCLUDED.removed_period`,
		boutID, s.TeamID, s.SkaterID, s.Number, s.Name, s.Captain, s.Alternate, s.FouledOut, s.Expelled, s.SafetyRemoved,
		s.InjurySitOut, s.PeriodInjuries, s.RemovedPeriod)
	return err
}

func (t txn) DeleteSkater(ctx context.Context, boutID, teamID, skaterID string) error {
	_, err := t.tx.Exec(ctx, `DELETE FROM bout_skaters WHERE bout_id = $1 AND team_id = $2 AND skater_id = $3`, boutID, teamID, skaterID)
	return err
}

func (t txn) UpsertPenalty(ctx context.Context, boutID string, p store.Penalty) error {
	_, err := t.tx.Exec(ctx, `INSERT INTO bout_penalties (bout_id, team_id, penalty_id, skater_id, code, period_no, jam_no, role,
			captain_served, box_trip_id)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
		ON CONFLICT (bout_id, team_id, penalty_id) DO UPDATE SET skater_id = EXCLUDED.skater_id, code = EXCLUDED.code,
			period_no = EXCLUDED.period_no, jam_no = EXCLUDED.jam_no, role = EXCLUDED.role, captain_served = EXCLUDED.captain_served,
			box_trip_id = EXCLUDED.box_trip_id`,
		boutID, p.TeamID, p.PenaltyID, p.SkaterID, p.Code, p.Period, p.Jam, p.Role, p.CaptainServed, p.BoxTripID)
	return err
}

func (t txn) DeletePenalty(ctx context.Context, boutID, teamID string, penaltyID int) error {
	_, err := t.tx.Exec(ctx, `DELETE FROM bout_penalties WHERE bout_id = $1 AND team_id = $2 AND penalty_id = $3`, boutID, teamID, penaltyID)
	return err
}

func (t txn) ActiveSponsors(ctx context.Context, leagueID, boutID string) ([]store.Sponsor, error) {
	rows, err := t.tx.Query(ctx, `SELECT s.sponsor_id, s.name, s.tier, s.asset_key, COALESCE(s.click_url, ''), s.display_ms
		FROM bout_sponsors bs JOIN sponsors s ON s.league_id = $1 AND s.sponsor_id = bs.sponsor_id
		WHERE bs.scope_id = $2 AND s.active
		ORDER BY bs.sort_order, s.sponsor_id`, leagueID, boutID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (store.Sponsor, error) {
		var s store.Sponsor
		err := row.Scan(&s.SponsorID, &s.Name, &s.Tier, &s.AssetKey, &s.ClickURL, &s.DisplayMs)
		return s, err
	})
}
