package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"time"

	"jamline/internal/engine"
	"jamline/internal/store"
)

var (
	ErrStaleLease             = errors.New("device does not hold the current lease for this role")
	ErrRoleNotPermitted       = errors.New("role is not permitted to issue this command")
	ErrUnknownCommand         = errors.New("unknown command type")
	ErrIdempotencyKeyRequired = errors.New("idempotency key is required and must be at most 200 characters")
	ErrIdempotencyKeyReused   = errors.New("idempotency key was already used for a different command")
	ErrInvalidCommand         = errors.New("command arguments are missing or invalid")
	ErrClockSkew              = errors.New("at_ms is too far from server time; resync with GET /api/time")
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

type RosterSkater struct {
	ID        string `json:"id"`
	Number    string `json:"number"`
	Name      string `json:"name,omitempty"`
	Captain   bool   `json:"captain,omitempty"`
	Alternate bool   `json:"alternate,omitempty"`
}

type Lineup struct {
	Jammer   string   `json:"jammer"`
	Pivot    string   `json:"pivot,omitempty"`
	Blockers []string `json:"blockers,omitempty"`
}

// Value and RemainingMs are pointers so an omitted argument is refused instead of meaning false or 0:00; replay of
// events stored before that change reads an absent value as the false or zero it was encoded from.
type Command struct {
	Type              string         `json:"type"`
	AtMs              int64          `json:"at_ms,omitempty"`
	Team              string         `json:"team,omitempty"`
	Period            int            `json:"period,omitempty"`
	Jam               int            `json:"jam,omitempty"`
	Trip              int            `json:"trip,omitempty"`
	Value             *bool          `json:"value,omitempty"`
	Points            TripPoints     `json:"points,omitzero"`
	RemainingMs       *int64         `json:"remaining_ms,omitempty"`
	SkaterID          string         `json:"skater_id,omitempty"`
	Penalties         int            `json:"penalties,omitempty"`
	BoxTripID         string         `json:"box_trip_id,omitempty"`
	RequesterSkaterID string         `json:"requester_skater_id,omitempty"`
	Code              string         `json:"code,omitempty"`
	CaptainServed     bool           `json:"captain_served,omitempty"`
	Reason            string         `json:"reason,omitempty"`
	Roster            []RosterSkater `json:"roster,omitempty"`
	Lineup            *Lineup        `json:"lineup,omitempty"`
}

type arg int

const (
	argValue arg = 1 << iota
	argRemaining
	argTeam
	argJam
	argBoxTrip
	argSkater
)

type permission struct {
	roles []string
	// clientTime honors the officiating device's calibrated at_ms, within MaxClockSkew, for taps whose instant is the record.
	clientTime bool
	args       arg
}

var (
	clockRoles   = []string{RoleSBO}
	timerRoles   = []string{RoleSBO, RoleJT}
	rulingRoles  = []string{RoleSBO, RoleHNSO}
	stopperRoles = []string{RoleSBO, RoleJT, RoleHNSO}
	scorerRoles  = []string{RoleSK1, RoleSK2}
	trackerRoles = []string{RolePLT1, RolePLT2}
	boxRoles     = []string{RolePBT}
)

// Roles follow WFTDA 5.1/5.1.2: the Jam Timer runs jams and timeouts, Head Referee rulings arrive through the SBO or Head NSO,
// Scorekeepers own their team's scoresheet, Penalty Lineup Trackers own their team's lineups and penalties, and the Penalty Box Timer owns the box.
var permissions = map[string]permission{
	"start_jam":                        {roles: timerRoles, clientTime: true},
	"end_jam":                          {roles: timerRoles, clientTime: true},
	"end_period":                       {roles: clockRoles, clientTime: true},
	"start_overtime":                   {roles: rulingRoles, clientTime: true},
	"start_additional_jam":             {roles: rulingRoles, clientTime: true},
	"clock_undo":                       {roles: clockRoles, clientTime: true},
	"start_official_timeout":           {roles: timerRoles, clientTime: true},
	"start_team_timeout":               {roles: timerRoles, clientTime: true, args: argTeam},
	"start_official_review":            {roles: timerRoles, clientTime: true, args: argTeam},
	"use_official_review_as_timeout":   {roles: timerRoles, clientTime: true, args: argTeam},
	"set_official_review_retained":     {roles: rulingRoles, clientTime: true, args: argTeam | argValue},
	"end_timeout":                      {roles: timerRoles, clientTime: true},
	"set_period_clock":                 {roles: clockRoles, clientTime: true, args: argRemaining},
	"set_next_jam_clock":               {roles: clockRoles, clientTime: true, args: argRemaining},
	"set_injury_continuation_upcoming": {roles: rulingRoles, clientTime: true, args: argValue},
	"set_injury":                       {roles: stopperRoles, args: argTeam | argJam | argValue},

	"set_lead":              {roles: scorerRoles, args: argTeam | argJam | argValue},
	"set_lost":              {roles: scorerRoles, args: argTeam | argJam | argValue},
	"advance_trip":          {roles: scorerRoles, args: argTeam | argJam},
	"record_star_pass":      {roles: scorerRoles, args: argTeam | argJam},
	"clear_star_pass":       {roles: scorerRoles, args: argTeam | argJam},
	"remove_scoring_trip":   {roles: scorerRoles, args: argTeam | argJam},
	"set_trip_score":        {roles: scorerRoles, args: argTeam | argJam},
	"correct_trip_score":    {roles: scorerRoles, args: argTeam | argJam},
	"set_calloff":           {roles: scorerRoles, args: argTeam | argJam | argValue},
	"set_scoresheet_injury": {roles: scorerRoles, args: argTeam | argJam | argValue},

	"set_jam_lineup":          {roles: trackerRoles, args: argTeam | argJam},
	"record_penalty":          {roles: append(slices.Clone(trackerRoles), RoleHNSO), args: argTeam | argJam | argSkater},
	"record_skater_injury":    {roles: append(slices.Clone(trackerRoles), RoleSBO, RoleHNSO), args: argTeam | argJam | argSkater | argValue},
	"set_team_roster":         {roles: []string{RoleHNSO}, args: argTeam},
	"remove_skater_from_play": {roles: []string{RoleHNSO}, args: argTeam | argSkater},

	"start_box_trip":              {roles: boxRoles, args: argTeam},
	"add_box_trip_penalty":        {roles: boxRoles, args: argBoxTrip},
	"remove_box_trip_penalty":     {roles: boxRoles, args: argBoxTrip},
	"set_box_trip_timing_stopped": {roles: boxRoles, args: argBoxTrip | argValue},
	"set_box_trip_standing":       {roles: boxRoles, args: argBoxTrip | argValue},
	"substitute_box_trip":         {roles: boxRoles, args: argBoxTrip | argSkater},
	"end_box_trip":                {roles: boxRoles, args: argBoxTrip},
}

// Team-bound roles are pinned to one side so two scorekeepers or trackers can never write each other's sheet.
var pinnedTeam = map[string]string{RoleSK1: "home", RoleSK2: "away", RolePLT1: "home", RolePLT2: "away"}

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

const maxIDLen = 64

func validArgs(p permission, cmd *Command) bool {
	if p.args&argValue != 0 && cmd.Value == nil || p.args&argRemaining != 0 && cmd.RemainingMs == nil {
		return false
	}
	if p.args&argJam != 0 && (cmd.Period <= 0 || cmd.Jam <= 0) {
		return false
	}
	if p.args&argBoxTrip != 0 {
		if n, err := strconv.Atoi(cmd.BoxTripID); err != nil || n <= 0 {
			return false
		}
	}
	if p.args&argSkater != 0 && cmd.SkaterID == "" {
		return false
	}
	if cmd.AtMs < 0 || cmd.Trip < 0 || cmd.Penalties < 0 || len(cmd.SkaterID) > maxIDLen || len(cmd.RequesterSkaterID) > maxIDLen ||
		len(cmd.Code) > 8 || len(cmd.Reason) > 32 || len(cmd.Roster) > 64 {
		return false
	}
	if cmd.Lineup != nil && (len(cmd.Lineup.Blockers) > 4 || len(cmd.Lineup.Jammer) > maxIDLen || len(cmd.Lineup.Pivot) > maxIDLen) {
		return false
	}
	return true
}

// authorize resolves the command's permission for the caller's role and pins team-bound roles to their side.
func authorize(role string, cmd *Command) (permission, error) {
	p, ok := permissions[cmd.Type]
	if !ok {
		return permission{}, ErrUnknownCommand
	}
	if !slices.Contains(p.roles, role) {
		return permission{}, ErrRoleNotPermitted
	}
	if team, pinned := pinnedTeam[role]; pinned {
		if cmd.Team != "" && cmd.Team != team {
			return permission{}, ErrRoleNotPermitted
		}
		cmd.Team = team
	}
	if p.args&argTeam != 0 {
		if _, ok := parseTeam(cmd.Team); !ok {
			return permission{}, ErrInvalidCommand
		}
	}
	if !validArgs(p, cmd) {
		return permission{}, ErrInvalidCommand
	}
	return p, nil
}

type CommandResult struct {
	BoutID string `json:"bout_id"`
	Seq    int64  `json:"seq"`
	Type   string `json:"type"`
	// ActorRole is NSO-internal; public fan-out and spectator reads omit it.
	ActorRole string   `json:"actor_role,omitempty"`
	AtMs      int64    `json:"at_ms"`
	BoxTripID string   `json:"box_trip_id,omitempty"`
	PenaltyID string   `json:"penalty_id,omitempty"`
	State     Snapshot `json:"state"`
	Replayed  bool     `json:"-"`
}

func (r CommandResult) public() CommandResult {
	r.ActorRole = ""
	return r
}

// ApplyCommand verifies the scoped token, then in one transaction: serializes on the bout row, fences on the locked role
// row's device_id + lease_epoch, honors the role-scoped Idempotency-Key, resumes the engine from its latest checkpoint,
// applies the command at a bounded, monotonic timestamp, appends one event, and reconciles every projection the command
// touched. Exactly one fan-out publish follows a fresh commit; a replayed key publishes nothing.
func (s *Service) ApplyCommand(ctx context.Context, token, boutID, idempotencyKey string, cmd Command) (CommandResult, error) {
	claims, err := s.tokens.verify(token, s.now(), s.maxSkew)
	if err != nil || claims.BoutID != boutID {
		return CommandResult{}, ErrInvalidToken
	}
	if idempotencyKey == "" || len(idempotencyKey) > 200 {
		return CommandResult{}, ErrIdempotencyKeyRequired
	}
	perm, err := authorize(claims.Role, &cmd)
	if err != nil {
		return CommandResult{}, err
	}
	if !perm.clientTime {
		cmd.AtMs = 0
	}
	if cmd.AtMs > 0 {
		if skew := time.Duration(cmd.AtMs-s.now().UnixMilli()) * time.Millisecond; skew > s.maxSkew || -skew > s.maxSkew {
			return CommandResult{}, ErrClockSkew
		}
	}
	raw, err := json.Marshal(cmd)
	if err != nil {
		return CommandResult{}, err
	}
	sum := sha256.Sum256(append([]byte(claims.Role+"\x00"), raw...))
	requestHash := hex.EncodeToString(sum[:])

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
		// The lease check precedes the idempotency lookup so a fenced device cannot read back cached responses.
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
		now := s.now()
		if rec, found, err := tx.Idempotency(ctx, boutID, claims.Role, idempotencyKey); err != nil {
			return err
		} else if found && now.Before(rec.ExpiresAt) {
			if rec.RequestHash != requestHash {
				return ErrIdempotencyKeyReused
			}
			if err := json.Unmarshal([]byte(rec.ResponseJSON), &result); err != nil {
				return err
			}
			result.Replayed = true
			return nil
		}

		r, err := replayBout(ctx, tx, bout, nil)
		if err != nil {
			return err
		}
		var before projection
		if r.lastSeq > 0 {
			before = project(r.game, r.lastAtMs)
		}
		applied := cmd
		if applied.AtMs == 0 {
			applied.AtMs = now.UnixMilli()
		}
		// Commit order is the record: a tap stamped before the last accepted transition lands at that transition instead of
		// being refused, so a slow or slightly skewed station can never wedge the bout.
		applied.AtMs = max(applied.AtMs, r.game.LastCommandMs())
		ids, err := applyToGame(r.game, applied)
		if err != nil {
			return &RejectedError{Err: err}
		}
		seq := r.lastSeq + 1
		payload, err := json.Marshal(applied)
		if err != nil {
			return err
		}
		if err := tx.InsertEvent(ctx, store.Event{
			BoutID: boutID, Seq: seq, ActorName: claims.OfficialName, ActorRole: claims.Role, EventType: applied.Type, PayloadJSON: string(payload),
		}); err != nil {
			return err
		}
		after := project(r.game, applied.AtMs)
		if err := writeProjection(ctx, tx, boutID, before, after); err != nil {
			return err
		}
		if err := updateSummary(ctx, tx, bout, r.game); err != nil {
			return err
		}
		if seq%snapshotEvery == 0 {
			if err := saveSnapshot(ctx, tx, boutID, seq, r.game, after); err != nil {
				return err
			}
		}
		result = commandResult(boutID, seq, claims.Role, applied, ids, r.game)
		response, err := json.Marshal(result)
		if err != nil {
			return err
		}
		return tx.UpsertIdempotency(ctx, boutID, store.IdempotencyRecord{
			ActorRole: claims.Role, Key: idempotencyKey, RequestHash: requestHash, Seq: seq, ResponseJSON: string(response),
			ExpiresAt: now.Add(idempotencyTTL),
		})
	})
	if err != nil {
		return CommandResult{}, err
	}
	if !result.Replayed {
		s.publish(ctx, boutChannel(boutID, "public"), result.public())
	}
	return result, nil
}

func updateSummary(ctx context.Context, tx store.Tx, bout store.Bout, game *engine.Game) error {
	st := game.State()
	status := bout.Status
	if status == store.BoutScheduled && st.Phase != engine.PhaseScheduled {
		status = store.BoutLive
	}
	return tx.UpdateBoutSummary(ctx, bout.ID, store.BoutSummary{
		Status: status, CurrentPeriod: st.Period, CurrentJam: st.Jam, InJam: st.Phase == engine.PhaseJam,
		InOvertime: st.InOvertime, InSuddenScore: st.InSuddenScoring,
	})
}

func commandResult(boutID string, seq int64, role string, cmd Command, ids createdIDs, game *engine.Game) CommandResult {
	result := CommandResult{BoutID: boutID, Seq: seq, Type: cmd.Type, ActorRole: role, AtMs: cmd.AtMs, State: snapshot(game, cmd.AtMs)}
	if ids.boxTrip != 0 {
		result.BoxTripID = strconv.Itoa(int(ids.boxTrip))
	}
	if ids.penalty != 0 {
		result.PenaltyID = strconv.Itoa(int(ids.penalty))
	}
	return result
}

type createdIDs struct {
	boxTrip engine.BoxTripID
	penalty engine.PenaltyID
}

func boolArg(v *bool) bool { return v != nil && *v }

func int64Arg(v *int64) int64 {
	if v == nil {
		return 0
	}
	return *v
}

func applyToGame(g *engine.Game, cmd Command) (createdIDs, error) {
	at := cmd.AtMs
	jam := engine.JamID{Period: cmd.Period, Number: cmd.Jam}
	team, _ := parseTeam(cmd.Team)
	value := boolArg(cmd.Value)
	points := engine.TripScore{BeforeStarPass: cmd.Points.BeforeStarPass, AfterStarPass: cmd.Points.AfterStarPass}
	boxTrip := func() engine.BoxTripID {
		n, _ := strconv.Atoi(cmd.BoxTripID)
		return engine.BoxTripID(n)
	}
	var ids createdIDs
	var err error

	switch cmd.Type {
	case "start_jam":
		err = g.StartJam(at)
	case "end_jam":
		err = g.EndJam(at)
	case "end_period":
		err = g.EndPeriod(at)
	case "start_overtime":
		err = g.StartOvertime(at)
	case "start_additional_jam":
		err = g.StartAdditionalJam(at)
	case "clock_undo":
		err = g.ClockUndo(at)
	case "start_official_timeout":
		err = g.StartOfficialTimeout(at)
	case "end_timeout":
		err = g.EndTimeout(at)
	case "set_period_clock":
		err = g.SetPeriodClock(at, int64Arg(cmd.RemainingMs))
	case "set_next_jam_clock":
		err = g.SetNextJamClock(at, int64Arg(cmd.RemainingMs))
	case "set_injury_continuation_upcoming":
		err = g.SetInjuryContinuationUpcoming(at, value)
	case "start_team_timeout":
		if cmd.RequesterSkaterID != "" {
			err = g.StartTeamTimeoutFor(at, team, cmd.RequesterSkaterID)
		} else {
			err = g.StartTeamTimeout(at, team)
		}
	case "start_official_review":
		if cmd.RequesterSkaterID != "" {
			err = g.StartOfficialReviewFor(at, team, cmd.RequesterSkaterID)
		} else {
			err = g.StartOfficialReview(at, team)
		}
	case "use_official_review_as_timeout":
		if cmd.RequesterSkaterID != "" {
			err = g.UseOfficialReviewAsTimeoutFor(at, team, cmd.RequesterSkaterID)
		} else {
			err = g.UseOfficialReviewAsTimeout(at, team)
		}
	case "set_official_review_retained":
		err = g.SetOfficialReviewRetained(at, team, value)
	case "set_lead":
		err = g.SetLead(jam, team, value)
	case "set_lost":
		err = g.SetLost(jam, team, value)
	case "advance_trip":
		err = g.AdvanceTrip(jam, team, cmd.Trip)
	case "record_star_pass":
		err = g.RecordStarPass(jam, team, cmd.Trip)
	case "clear_star_pass":
		err = g.ClearStarPass(jam, team)
	case "remove_scoring_trip":
		err = g.RemoveScoringTrip(jam, team, cmd.Trip)
	case "set_trip_score":
		err = g.SetTripScore(jam, team, cmd.Trip, points)
	case "correct_trip_score":
		err = g.CorrectTripScore(at, jam, team, cmd.Trip, points)
	case "set_calloff":
		err = g.SetCalloff(at, jam, team, value)
	case "set_injury":
		err = g.SetInjury(at, jam, team, value)
	case "set_scoresheet_injury":
		err = g.SetScoresheetInjury(at, jam, team, value)
	case "set_team_roster":
		roster := make([]engine.Skater, len(cmd.Roster))
		for i, sk := range cmd.Roster {
			roster[i] = engine.Skater{ID: sk.ID, Number: sk.Number, Name: sk.Name, Captain: sk.Captain, Alternate: sk.Alternate}
		}
		err = g.SetTeamRoster(team, roster)
	case "set_jam_lineup":
		if cmd.Lineup == nil {
			return ids, ErrInvalidCommand
		}
		err = g.SetJamLineup(jam, team, cmd.Lineup.Jammer, cmd.Lineup.Pivot, cmd.Lineup.Blockers)
	case "record_penalty":
		ids.penalty, err = g.RecordPenalty(at, team, cmd.SkaterID, cmd.Code, jam, cmd.CaptainServed)
	case "record_skater_injury":
		err = g.RecordSkaterInjury(at, jam, team, cmd.SkaterID, value)
	case "remove_skater_from_play":
		err = g.RemoveSkaterFromPlay(at, team, cmd.SkaterID, cmd.Reason)
	case "start_box_trip":
		ids.boxTrip, err = g.StartBoxTrip(at, team, cmd.SkaterID, cmd.Penalties)
	case "add_box_trip_penalty":
		ids.boxTrip, err = boxTrip(), g.AddBoxTripPenalty(at, boxTrip())
	case "remove_box_trip_penalty":
		ids.boxTrip, err = boxTrip(), g.RemoveBoxTripPenalty(at, boxTrip())
	case "set_box_trip_timing_stopped":
		ids.boxTrip, err = boxTrip(), g.SetBoxTripTimingStopped(at, boxTrip(), value)
	case "set_box_trip_standing":
		ids.boxTrip, err = boxTrip(), g.SetBoxTripStanding(at, boxTrip(), value)
	case "substitute_box_trip":
		ids.boxTrip, err = boxTrip(), g.SubstituteBoxTrip(at, boxTrip(), cmd.SkaterID)
	case "end_box_trip":
		ids.boxTrip, err = boxTrip(), g.EndBoxTrip(at, boxTrip())
	default:
		return ids, ErrUnknownCommand
	}
	return ids, err
}
