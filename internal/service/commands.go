package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"

	"jamline/internal/engine"
	"jamline/internal/store"
)

var (
	ErrStaleLease             = errors.New("device does not hold the current lease for this role")
	ErrRoleNotPermitted       = errors.New("role is not permitted to issue this command")
	ErrUnknownCommand         = errors.New("unknown command type")
	ErrIdempotencyKeyRequired = errors.New("idempotency key is required and must be at most 200 characters")
	ErrIdempotencyKeyReused   = errors.New("idempotency key was already used for a different command")
	ErrInvalidCommand         = errors.New("command arguments are invalid")
)

// RejectedError carries an engine rule rejection; nothing is committed or published.
type RejectedError struct {
	Err error
}

func (e *RejectedError) Error() string { return "command rejected: " + e.Err.Error() }
func (e *RejectedError) Unwrap() error { return e.Err }

type TripPoints struct {
	BeforeStarPass int `json:"before_star_pass"`
	AfterStarPass  int `json:"after_star_pass"`
}

type Command struct {
	Type        string     `json:"type"`
	AtMs        int64      `json:"at_ms,omitempty"`
	Team        string     `json:"team,omitempty"`
	Period      int        `json:"period,omitempty"`
	Jam         int        `json:"jam,omitempty"`
	Trip        int        `json:"trip,omitempty"`
	Value       bool       `json:"value,omitempty"`
	Points      TripPoints `json:"points,omitzero"`
	RemainingMs int64      `json:"remaining_ms,omitempty"`
	SkaterID    string     `json:"skater_id,omitempty"`
	Penalties   int        `json:"penalties,omitempty"`
	BoxTripID   string     `json:"box_trip_id,omitempty"`
}

type domain int

const (
	domainClock domain = iota + 1
	domainScoring
	domainBox
)

func commandDomain(kind string) (domain, bool) {
	switch kind {
	case "start_jam", "end_jam", "end_period", "start_overtime", "start_additional_jam", "clock_undo",
		"start_official_timeout", "start_team_timeout", "start_official_review", "use_official_review_as_timeout",
		"set_official_review_retained", "end_timeout", "set_period_clock", "set_next_jam_clock", "set_injury_continuation_upcoming":
		return domainClock, true
	case "set_lead", "set_lost", "advance_trip", "record_star_pass", "clear_star_pass", "remove_scoring_trip",
		"set_trip_score", "correct_trip_score", "set_calloff", "set_injury", "set_scoresheet_injury":
		return domainScoring, true
	case "start_box_trip", "add_box_trip_penalty", "remove_box_trip_penalty", "set_box_trip_timing_stopped", "end_box_trip":
		return domainBox, true
	}
	return 0, false
}

func teamID(side engine.TeamSide) string {
	if side == engine.Away {
		return "away"
	}
	return "home"
}

func parseTeam(id string) (engine.TeamSide, bool) {
	switch id {
	case "home":
		return engine.Home, true
	case "away":
		return engine.Away, true
	}
	return 0, false
}

// authorize maps each write domain to the one role that owns it, so concurrent NSOs write disjoint rows: SK1/SK2 are pinned to their team.
func authorize(role string, d domain, cmd *Command) error {
	switch d {
	case domainClock:
		if role != RoleSBO {
			return ErrRoleNotPermitted
		}
	case domainScoring:
		team := map[string]string{RoleSK1: "home", RoleSK2: "away"}[role]
		if team == "" || (cmd.Team != "" && cmd.Team != team) {
			return ErrRoleNotPermitted
		}
		cmd.Team = team
	case domainBox:
		if role != RolePBT {
			return ErrRoleNotPermitted
		}
	}
	return nil
}

type Score struct {
	Home int `json:"home"`
	Away int `json:"away"`
}

type Snapshot struct {
	Phase           engine.GamePhase   `json:"phase"`
	Period          int                `json:"period"`
	Jam             int                `json:"jam"`
	PeriodClock     engine.ClockAnchor `json:"period_clock"`
	JamClock        engine.ClockAnchor `json:"jam_clock"`
	LineupClock     engine.ClockAnchor `json:"lineup_clock"`
	TimeoutClock    engine.ClockAnchor `json:"timeout_clock"`
	TimeoutKind     engine.TimeoutKind `json:"timeout_kind"`
	TimeoutTeam     string             `json:"timeout_team,omitempty"`
	InOvertime      bool               `json:"in_overtime"`
	InSuddenScoring bool               `json:"in_sudden_scoring"`
	Score           Score              `json:"score"`
}

type CommandResult struct {
	BoutID    string   `json:"bout_id"`
	Seq       int64    `json:"seq"`
	Type      string   `json:"type"`
	ActorRole string   `json:"actor_role"`
	AtMs      int64    `json:"at_ms"`
	BoxTripID string   `json:"box_trip_id,omitempty"`
	State     Snapshot `json:"state"`
	Replayed  bool     `json:"-"`
}

// ApplyCommand verifies the scoped token, then in one transaction: serializes on the bout row, honors Idempotency-Key,
// fences on the locked role row's device_id + lease_epoch, replays the event log through the engine, applies the command,
// and appends one event. Exactly one fan-out publish follows a fresh commit; a replayed key publishes nothing.
func (s *Service) ApplyCommand(ctx context.Context, token, boutID, idempotencyKey string, cmd Command) (CommandResult, error) {
	claims, err := s.tokens.verify(token, s.now())
	if err != nil || claims.BoutID != boutID {
		return CommandResult{}, ErrInvalidToken
	}
	if idempotencyKey == "" || len(idempotencyKey) > 200 {
		return CommandResult{}, ErrIdempotencyKeyRequired
	}
	d, ok := commandDomain(cmd.Type)
	if !ok {
		return CommandResult{}, ErrUnknownCommand
	}
	raw, err := json.Marshal(cmd)
	if err != nil {
		return CommandResult{}, err
	}
	sum := sha256.Sum256(raw)
	requestHash := hex.EncodeToString(sum[:])
	if err := authorize(claims.Role, d, &cmd); err != nil {
		return CommandResult{}, err
	}

	var result CommandResult
	err = s.repo.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		result = CommandResult{}
		// Every command locks and rewrites the bout row so same-bout writers allocate dense event seqs by serializing here
		// (DSQL OCC or PostgreSQL repeatable read aborts the loser with 40001) instead of failing on a duplicate seq key.
		bout, err := tx.LockBout(ctx, boutID)
		if errors.Is(err, store.ErrNotFound) {
			return ErrBoutNotFound
		}
		if err != nil {
			return err
		}
		if bout.Status == store.BoutFinal {
			return ErrBoutFinal
		}
		if rec, found, err := tx.Idempotency(ctx, boutID, idempotencyKey); err != nil {
			return err
		} else if found {
			if rec.RequestHash != requestHash {
				return ErrIdempotencyKeyReused
			}
			if err := json.Unmarshal([]byte(rec.ResponseJSON), &result); err != nil {
				return err
			}
			result.Replayed = true
			return nil
		}
		// FOR UPDATE puts the lease row in this transaction's conflict set, so an approval that bumps lease_epoch
		// concurrently forces a retry that then sees the new epoch and rejects this device.
		lock, err := tx.RoleLockForUpdate(ctx, boutID, claims.Role, claims.DeviceID)
		if errors.Is(err, store.ErrNotFound) {
			return ErrStaleLease
		}
		if err != nil {
			return err
		}
		if lock.Status != store.RoleLocked || lock.LeaseEpoch != claims.LeaseEpoch {
			return ErrStaleLease
		}

		game, events, err := replayBout(ctx, tx, bout, nil)
		if err != nil {
			return err
		}

		nowMs := s.now().UnixMilli()
		if d != domainClock || cmd.AtMs <= 0 {
			cmd.AtMs = nowMs
		}
		boxTrip, err := applyToGame(game, cmd)
		if err != nil {
			return &RejectedError{Err: err}
		}
		seq := int64(len(events)) + 1
		if len(events) > 0 {
			seq = events[len(events)-1].Seq + 1
		}
		payload, err := json.Marshal(cmd)
		if err != nil {
			return err
		}
		if err := tx.InsertEvent(ctx, store.Event{
			BoutID: boutID, Seq: seq, ActorName: claims.OfficialName, ActorRole: claims.Role, EventType: cmd.Type, PayloadJSON: string(payload),
		}); err != nil {
			return err
		}
		if err := project(ctx, tx, boutID, bout.Status, d, game, cmd); err != nil {
			return err
		}

		result = commandResult(boutID, seq, claims.Role, cmd, boxTrip, game)
		response, err := json.Marshal(result)
		if err != nil {
			return err
		}
		return tx.InsertIdempotency(ctx, boutID, store.IdempotencyRecord{
			Key: idempotencyKey, RequestHash: requestHash, Seq: seq, ResponseJSON: string(response),
		})
	})
	if err != nil {
		return CommandResult{}, err
	}
	if !result.Replayed {
		s.publish(ctx, boutChannel(boutID, "public"), result)
	}
	return result, nil
}

// replayBout rebuilds the engine from the bout's ruleset and event log; visit sees the game right after each event applies.
func replayBout(ctx context.Context, tx store.Tx, bout store.Bout, visit func(store.Event, Command, engine.BoxTripID, *engine.Game)) (*engine.Game, []store.Event, error) {
	var rules engine.Ruleset
	if err := json.Unmarshal([]byte(bout.RulesetJSON), &rules); err != nil {
		return nil, nil, err
	}
	game, err := engine.NewGame(rules)
	if err != nil {
		return nil, nil, err
	}
	events, err := tx.Events(ctx, bout.ID)
	if err != nil {
		return nil, nil, err
	}
	for _, e := range events {
		var past Command
		if err := json.Unmarshal([]byte(e.PayloadJSON), &past); err != nil {
			return nil, nil, fmt.Errorf("decode event %d: %w", e.Seq, err)
		}
		boxTrip, err := applyToGame(game, past)
		if err != nil {
			return nil, nil, fmt.Errorf("replay event %d: %w", e.Seq, err)
		}
		if visit != nil {
			visit(e, past, boxTrip, game)
		}
	}
	return game, events, nil
}

func commandResult(boutID string, seq int64, role string, cmd Command, boxTrip engine.BoxTripID, game *engine.Game) CommandResult {
	result := CommandResult{BoutID: boutID, Seq: seq, Type: cmd.Type, ActorRole: role, AtMs: cmd.AtMs, State: snapshot(game)}
	if boxTrip != 0 {
		result.BoxTripID = strconv.Itoa(int(boxTrip))
	}
	return result
}

func snapshot(game *engine.Game) Snapshot {
	st := game.State()
	score := game.Score()
	snap := Snapshot{
		Phase: st.Phase, Period: st.Period, Jam: st.Jam,
		PeriodClock: st.PeriodClock, JamClock: st.JamClock, LineupClock: st.LineupClock, TimeoutClock: st.TimeoutClock,
		TimeoutKind: st.TimeoutKind, InOvertime: st.InOvertime, InSuddenScoring: st.InSuddenScoring,
		Score: Score{Home: score.Home, Away: score.Away},
	}
	if st.TimeoutTeam != 0 {
		snap.TimeoutTeam = teamID(st.TimeoutTeam)
	}
	return snap
}

// project writes only the rows owned by the command's write domain, keeping SBO, SK1, SK2, and PBT on disjoint keys.
func project(ctx context.Context, tx store.Tx, boutID, status string, d domain, game *engine.Game, cmd Command) error {
	st := game.State()
	if status == store.BoutScheduled && st.Phase != engine.PhaseScheduled {
		status = store.BoutLive
	}
	if err := tx.UpdateBoutSummary(ctx, boutID, store.BoutSummary{
		Status: status, CurrentPeriod: st.Period, CurrentJam: st.Jam, InJam: st.Phase == engine.PhaseJam,
		InOvertime: st.InOvertime, InSuddenScore: st.InSuddenScoring,
	}); err != nil {
		return err
	}
	switch d {
	case domainClock:
		clock := func(kind string, c engine.ClockAnchor) store.Clock {
			return store.Clock{Type: kind, Running: c.Running, BaseMs: c.BaseMs, StartedAtServerMs: c.StartedAtServerMs, MaxMs: c.MaxMs, CountDown: c.CountDown}
		}
		return tx.UpsertClocks(ctx, boutID, []store.Clock{
			clock("period", st.PeriodClock), clock("jam", st.JamClock), clock("lineup", st.LineupClock), clock("timeout", st.TimeoutClock),
		})
	case domainScoring:
		side, _ := parseTeam(cmd.Team)
		score, ok := game.TeamJamScore(engine.JamID{Period: cmd.Period, Number: cmd.Jam}, side)
		if !ok {
			return nil
		}
		trips := make([]store.ScoringTrip, len(score.Trips))
		for i, t := range score.Trips {
			trips[i] = store.ScoringTrip{TripNo: i + 1, Points: t.BeforeStarPass + t.AfterStarPass, AfterSP: score.StarPassTrip > 0 && i+1 >= score.StarPassTrip}
		}
		return tx.ReplaceScoringTrips(ctx, boutID, cmd.Period, cmd.Jam, cmd.Team, trips)
	case domainBox:
		for _, trip := range game.BoxTrips(cmd.AtMs) {
			if err := tx.UpsertBoxTrip(ctx, boutID, store.BoxTrip{
				ID: strconv.Itoa(int(trip.ID)), TeamID: teamID(trip.Team), SkaterID: trip.SkaterID, IsCurrent: !trip.Ended,
				ClockRunning: trip.Served.Running && !trip.TimingStopped, BaseMs: trip.DurationMs - trip.Served.BaseMs,
				StartedAtServerMs: trip.Served.StartedAtServerMs,
			}); err != nil {
				return err
			}
		}
	}
	return nil
}

func applyToGame(g *engine.Game, cmd Command) (engine.BoxTripID, error) {
	at := cmd.AtMs
	jam := engine.JamID{Period: cmd.Period, Number: cmd.Jam}
	team, hasTeam := parseTeam(cmd.Team)
	points := engine.TripScore{BeforeStarPass: cmd.Points.BeforeStarPass, AfterStarPass: cmd.Points.AfterStarPass}

	switch cmd.Type {
	case "start_jam":
		return 0, g.StartJam(at)
	case "end_jam":
		return 0, g.EndJam(at)
	case "end_period":
		return 0, g.EndPeriod(at)
	case "start_overtime":
		return 0, g.StartOvertime(at)
	case "start_additional_jam":
		return 0, g.StartAdditionalJam(at)
	case "clock_undo":
		return 0, g.ClockUndo(at)
	case "start_official_timeout":
		return 0, g.StartOfficialTimeout(at)
	case "end_timeout":
		return 0, g.EndTimeout(at)
	case "set_period_clock":
		return 0, g.SetPeriodClock(at, cmd.RemainingMs)
	case "set_next_jam_clock":
		return 0, g.SetNextJamClock(at, cmd.RemainingMs)
	case "set_injury_continuation_upcoming":
		return 0, g.SetInjuryContinuationUpcoming(at, cmd.Value)
	case "add_box_trip_penalty", "remove_box_trip_penalty", "set_box_trip_timing_stopped", "end_box_trip":
		return applyToBoxTrip(g, cmd)
	}
	if !hasTeam {
		return 0, ErrInvalidCommand
	}
	switch cmd.Type {
	case "start_team_timeout":
		return 0, g.StartTeamTimeout(at, team)
	case "start_official_review":
		return 0, g.StartOfficialReview(at, team)
	case "use_official_review_as_timeout":
		return 0, g.UseOfficialReviewAsTimeout(at, team)
	case "set_official_review_retained":
		return 0, g.SetOfficialReviewRetained(at, team, cmd.Value)
	case "set_lead":
		return 0, g.SetLead(jam, team, cmd.Value)
	case "set_lost":
		return 0, g.SetLost(jam, team, cmd.Value)
	case "advance_trip":
		return 0, g.AdvanceTrip(jam, team, cmd.Trip)
	case "record_star_pass":
		return 0, g.RecordStarPass(jam, team, cmd.Trip)
	case "clear_star_pass":
		return 0, g.ClearStarPass(jam, team)
	case "remove_scoring_trip":
		return 0, g.RemoveScoringTrip(jam, team, cmd.Trip)
	case "set_trip_score":
		return 0, g.SetTripScore(jam, team, cmd.Trip, points)
	case "correct_trip_score":
		return 0, g.CorrectTripScore(at, jam, team, cmd.Trip, points)
	case "set_calloff":
		return 0, g.SetCalloff(at, jam, team, cmd.Value)
	case "set_injury":
		return 0, g.SetInjury(at, jam, team, cmd.Value)
	case "set_scoresheet_injury":
		return 0, g.SetScoresheetInjury(at, jam, team, cmd.Value)
	case "start_box_trip":
		return g.StartBoxTrip(at, team, cmd.SkaterID, cmd.Penalties)
	}
	return 0, ErrUnknownCommand
}

func applyToBoxTrip(g *engine.Game, cmd Command) (engine.BoxTripID, error) {
	n, err := strconv.Atoi(cmd.BoxTripID)
	if err != nil || n <= 0 {
		return 0, ErrInvalidCommand
	}
	id := engine.BoxTripID(n)
	switch cmd.Type {
	case "add_box_trip_penalty":
		return id, g.AddBoxTripPenalty(cmd.AtMs, id)
	case "remove_box_trip_penalty":
		return id, g.RemoveBoxTripPenalty(cmd.AtMs, id)
	case "set_box_trip_timing_stopped":
		return id, g.SetBoxTripTimingStopped(cmd.AtMs, id, cmd.Value)
	default:
		return id, g.EndBoxTrip(cmd.AtMs, id)
	}
}
