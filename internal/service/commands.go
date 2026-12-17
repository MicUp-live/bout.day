package service

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"jamline/internal/engine"
	"jamline/internal/store"
)

var (
	ErrStaleLease             = errors.New("device does not hold the current lease for this station")
	ErrRoleNotPermitted       = errors.New("role is not permitted to issue this command")
	ErrUnknownCommand         = errors.New("unknown command type")
	ErrIdempotencyKeyRequired = errors.New("idempotency key is required and must be at most 200 characters")
	ErrIdempotencyKeyReused   = errors.New("idempotency key was already used for a different command")
	ErrInvalidCommand         = errors.New("command arguments are missing or invalid")
	ErrDriftExceeded          = errors.New("client_occurred_at_server_ms is outside the allowed drift; resync with GET /api/time")
	ErrPreconditionFailed     = errors.New("command precondition no longer holds")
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

// Value and RemainingMs are pointers so an omitted argument is refused instead of meaning false or 0:00. AtMs is the
// server-side instant recorded in the event log; clients send client_occurred_at_server_ms instead.
type Command struct {
	Type              string         `json:"type"`
	ClientAtMs        int64          `json:"client_occurred_at_server_ms,omitempty"`
	EnteredAtMs       int64          `json:"entered_at_ms,omitempty"`
	AtMs              int64          `json:"at_ms,omitempty"`
	ExpectedPeriod    int            `json:"expected_period,omitempty"`
	ExpectedJam       int            `json:"expected_jam,omitempty"`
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
	PenaltyID         string         `json:"penalty_id,omitempty"`
	RequesterSkaterID string         `json:"requester_skater_id,omitempty"`
	Code              string         `json:"code,omitempty"`
	Role              string         `json:"role,omitempty"`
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
	argPenalty
	argSkater
	argExpected
)

// domain names the station whose bout_role_leases row a command fences on; the SK and PLT domains resolve per team.
type domain int

const (
	domainNone domain = iota // hnso-only commands: fenced on the bout status row instead
	domainClock
	domainScore
	domainLineup
	domainPenalty
	domainBox
)

type permission struct {
	domain domain
	// clientTime honors the SBO's calibrated client_occurred_at_server_ms, within the drift bounds, for taps whose instant is the record.
	clientTime bool
	args       arg
}

// Every command belongs to exactly one station: the SBO owns clocks and jam flow (the Jam Timer reads or shares the SBO
// station), SK1/SK2 own their team's scoresheet, PLT1/PLT2 their team's lineups and skater injuries, PT records
// penalties, PBT runs the box, and the Head NSO may act in any domain.
var permissions = map[string]permission{
	"start_jam":                        {domain: domainClock, clientTime: true},
	"end_jam":                          {domain: domainClock, clientTime: true},
	"end_period":                       {domain: domainClock, clientTime: true},
	"commit_clock_expiry":              {domain: domainClock, clientTime: true, args: argExpected},
	"start_overtime":                   {domain: domainClock, clientTime: true},
	"set_sudden_scoring":               {domain: domainClock, clientTime: true, args: argValue},
	"start_additional_jam":             {domain: domainClock, clientTime: true},
	"clock_undo":                       {domain: domainClock, clientTime: true},
	"start_official_timeout":           {domain: domainClock, clientTime: true},
	"start_team_timeout":               {domain: domainClock, clientTime: true, args: argTeam},
	"start_official_review":            {domain: domainClock, clientTime: true, args: argTeam},
	"use_official_review_as_timeout":   {domain: domainClock, clientTime: true, args: argTeam},
	"set_official_review_retained":     {domain: domainClock, clientTime: true, args: argTeam | argValue},
	"end_timeout":                      {domain: domainClock, clientTime: true},
	"set_period_clock":                 {domain: domainClock, clientTime: true, args: argRemaining},
	"set_next_jam_clock":               {domain: domainClock, clientTime: true, args: argRemaining},
	"set_injury_continuation_upcoming": {domain: domainClock, clientTime: true, args: argValue},
	"set_injury":                       {domain: domainClock, args: argTeam | argJam | argValue},

	"set_lead":              {domain: domainScore, args: argTeam | argJam | argValue},
	"set_lost":              {domain: domainScore, args: argTeam | argJam | argValue},
	"advance_trip":          {domain: domainScore, args: argTeam | argJam},
	"record_star_pass":      {domain: domainScore, args: argTeam | argJam},
	"clear_star_pass":       {domain: domainScore, args: argTeam | argJam},
	"remove_scoring_trip":   {domain: domainScore, args: argTeam | argJam},
	"set_trip_score":        {domain: domainScore, args: argTeam | argJam},
	"correct_trip_score":    {domain: domainScore, args: argTeam | argJam},
	"set_calloff":           {domain: domainScore, args: argTeam | argJam | argValue},
	"set_scoresheet_injury": {domain: domainScore, args: argTeam | argJam | argValue},

	"set_jam_lineup":       {domain: domainLineup, args: argTeam | argJam},
	"record_skater_injury": {domain: domainLineup, args: argTeam | argJam | argSkater | argValue},

	"record_penalty": {domain: domainPenalty, args: argTeam | argJam | argSkater},
	"edit_penalty":   {domain: domainPenalty, args: argPenalty | argTeam | argJam | argSkater},
	"remove_penalty": {domain: domainPenalty, args: argPenalty},

	"start_box_trip":              {domain: domainBox, args: argTeam},
	"force_seat_box_trip":         {domain: domainBox, args: argBoxTrip},
	"set_box_trip_role":           {domain: domainBox, args: argBoxTrip},
	"add_box_trip_penalty":        {domain: domainBox, args: argBoxTrip},
	"remove_box_trip_penalty":     {domain: domainBox, args: argBoxTrip},
	"set_box_trip_timing_stopped": {domain: domainBox, args: argBoxTrip | argValue},
	"set_box_trip_standing":       {domain: domainBox, args: argBoxTrip | argValue},
	"substitute_box_trip":         {domain: domainBox, args: argBoxTrip | argSkater},
	"end_box_trip":                {domain: domainBox, args: argBoxTrip},

	"set_team_roster":         {domain: domainNone, args: argTeam},
	"remove_skater_from_play": {domain: domainNone, args: argTeam | argSkater},
	"restore_skater_to_play":  {domain: domainNone, args: argTeam | argSkater},
}

// Team-bound roles are pinned to one side so two scorekeepers or trackers can never write each other's sheet.
// jtCommands are the infield jam-flow controls an active electronic Jam Timer (eJT) may issue when claimed.
var jtCommands = map[string]bool{
	"start_jam":              true,
	"end_jam":                true,
	"commit_clock_expiry":    true,
	"start_official_timeout": true,
	"end_timeout":            true,
	"clock_undo":             true,
}

var pinnedTeam = map[string]string{RoleSK1: "home", RoleSK2: "away", RolePLT1: "home", RolePLT2: "away", RolePT1: "home", RolePT2: "away"}

// leaseRole is the station row a command in domain d for team fences on.
func leaseRole(d domain, team string) string {
	switch d {
	case domainClock:
		return RoleSBO
	case domainScore:
		if team == "away" {
			return RoleSK2
		}
		return RoleSK1
	case domainLineup:
		if team == "away" {
			return RolePLT2
		}
		return RolePLT1
	case domainPenalty:
		if team == "away" {
			return RolePT2
		}
		return RolePT1
	case domainBox:
		return RolePBT
	}
	return ""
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

const maxIDLen = 64

func validPositiveInt(s string) bool {
	n, err := strconv.Atoi(s)
	return err == nil && n > 0
}

func validArgBounds(cmd *Command) bool {
	if cmd.ClientAtMs < 0 || cmd.Trip < 0 || cmd.Penalties < 0 || len(cmd.SkaterID) > maxIDLen || len(cmd.RequesterSkaterID) > maxIDLen ||
		len(cmd.Code) > 8 || len(cmd.Reason) > 32 || len(cmd.Roster) > 64 {
		return false
	}
	if cmd.Lineup == nil {
		return true
	}
	for _, id := range cmd.Lineup.Blockers {
		if len(id) > maxIDLen {
			return false
		}
	}
	return len(cmd.Lineup.Blockers) <= 15 && len(cmd.Lineup.Jammer) <= maxIDLen && len(cmd.Lineup.Pivot) <= maxIDLen
}

func validArgs(p permission, cmd *Command) bool {
	checks := []struct {
		flag arg
		ok   bool
	}{
		{argValue, cmd.Value != nil},
		{argRemaining, cmd.RemainingMs != nil},
		{argJam, cmd.Period > 0 && cmd.Jam > 0},
		{argExpected, cmd.ExpectedPeriod > 0 && cmd.ExpectedJam >= 0},
		{argBoxTrip, validPositiveInt(cmd.BoxTripID)},
		{argPenalty, validPositiveInt(cmd.PenaltyID)},
		{argSkater, cmd.SkaterID != ""},
	}
	for _, c := range checks {
		if p.args&c.flag != 0 && !c.ok {
			return false
		}
	}
	return validArgBounds(cmd)
}

func resolveCallerLease(role string, p permission, cmd *Command) string {
	lease := leaseRole(p.domain, cmd.Team)
	switch role {
	case RoleSK:
		if p.domain == domainScore {
			return RoleSK
		}
	case RolePT:
		if p.domain == domainPenalty {
			return RolePT
		}
	case RolePLT:
		if p.domain == domainLineup {
			return RolePLT
		}
	case RoleJT:
		if jtCommands[cmd.Type] {
			return RoleJT
		}
	}
	return lease
}

// authorize resolves the command's permission for the caller's role, pins team-bound roles to their side, and returns
// the lease row the command fences on.
func authorize(role string, cmd *Command) (permission, string, error) {
	if isCoachRole(role) {
		return permission{}, "", ErrRoleNotPermitted
	}
	p, ok := permissions[cmd.Type]
	if !ok {
		return permission{}, "", ErrUnknownCommand
	}
	if team, pinned := pinnedTeam[role]; pinned {
		if cmd.Team != "" && cmd.Team != team {
			return permission{}, "", ErrRoleNotPermitted
		}
		cmd.Team = team
	}
	if p.args&argTeam != 0 {
		if _, ok := parseTeam(cmd.Team); !ok {
			return permission{}, "", ErrInvalidCommand
		}
	}
	lease := resolveCallerLease(role, p, cmd)
	if role != RoleHNSO && (lease == "" || lease != role) {
		return permission{}, "", ErrRoleNotPermitted
	}
	if !validArgs(p, cmd) {
		return permission{}, "", ErrInvalidCommand
	}
	return p, lease, nil
}

type CommandResult struct {
	BoutID      string `json:"bout_id"`
	EventID     string `json:"event_id"`
	CreatedAtMs int64  `json:"created_at_ms"`
	Type        string `json:"type"`
	// ActorRole is NSO-internal; public fan-out and spectator reads omit it.
	ActorRole string   `json:"actor_role,omitempty"`
	AtMs      int64    `json:"at_ms"`
	BoxTripID string   `json:"box_trip_id,omitempty"`
	PenaltyID string   `json:"penalty_id,omitempty"`
	State     Snapshot `json:"state"`
	Replayed  bool     `json:"-"`
}

// ApplyCommand verifies the scoped token, then in one transaction: fences on the station's bout_role_leases row FOR UPDATE
// (DSQL validates write-write conflicts only, so the locking read is what turns a concurrent approve, revoke, or finalize
// into a 40001 instead of a write-skew commit), honors the role-scoped Idempotency-Key, hydrates the engine from the
// bout's latest state row, applies the command at a bounded, monotonic instant, appends one event and the next state
// row, and publishes after commit.
// Routine NSO commands never lock the bout row; the Head NSO locks it so a concurrent finalize always conflicts.
type commandTxInput struct {
	recoverAfter *int64
	receivedAtMs int64
	enteredAtMs  int64
	claims       Claims
	boutID       string
	perm         permission
	lease        string
	cmd          Command
	scopedKey    string
	requestHash  string
}

func (s *Service) ApplyCommand(ctx context.Context, token, boutID, idempotencyKey string, cmd Command) (CommandResult, error) {
	in, err := s.prepareCommand(token, boutID, idempotencyKey, cmd, s.now())
	if err != nil {
		return CommandResult{}, err
	}
	return s.commitCommands(ctx, []commandTxInput{in})
}

func (s *Service) prepareCommand(token, boutID, idempotencyKey string, cmd Command, received time.Time) (commandTxInput, error) {
	claims, err := s.tokens.verify(token, received, s.maxFuture)
	if err != nil || claims.BoutID != boutID {
		return commandTxInput{}, ErrInvalidToken
	}
	if idempotencyKey == "" || len(idempotencyKey) > 200 {
		return commandTxInput{}, ErrIdempotencyKeyRequired
	}
	cmd.AtMs = 0
	perm, lease, err := authorize(claims.Role, &cmd)
	if err != nil {
		return commandTxInput{}, err
	}
	if !perm.clientTime {
		cmd.ClientAtMs = 0
	}
	if cmd.EnteredAtMs < 0 || cmd.EnteredAtMs != 0 && !isScoreAuditCommand(cmd.Type) {
		return commandTxInput{}, ErrInvalidCommand
	}
	// Entry time is private evidence, not part of command identity or catch-up.
	enteredAtMs := cmd.EnteredAtMs
	cmd.EnteredAtMs = 0
	raw, err := json.Marshal(cmd)
	if err != nil {
		return commandTxInput{}, err
	}
	return commandTxInput{
		receivedAtMs: received.UnixMilli(), enteredAtMs: enteredAtMs,
		claims: claims, boutID: boutID, perm: perm, lease: lease, cmd: cmd,
		scopedKey:   claims.Role + ":" + idempotencyKey,
		requestHash: sha256Hex(claims.Role + "\x00" + string(raw)),
	}, nil
}

type clockRecovery struct {
	After *int64 `json:"after_ts"`
	Taps  []struct {
		Key     string  `json:"key"`
		Command Command `json:"command"`
	} `json:"taps"`
}

func (s *Service) recoverClock(ctx context.Context, token, boutID string, recovery clockRecovery) (CommandResult, error) {
	if recovery.After == nil || len(recovery.Taps) == 0 || len(recovery.Taps) > 16 {
		return CommandResult{}, ErrInvalidCommand
	}
	now := s.now()
	inputs := make([]commandTxInput, len(recovery.Taps))
	keys := make(map[string]bool)
	for i, tap := range recovery.Taps {
		in, err := s.prepareCommand(token, boutID, tap.Key, tap.Command, now)
		if err != nil {
			return CommandResult{}, err
		}
		if keys[tap.Key] || in.perm.domain != domainClock || in.cmd.ClientAtMs == 0 {
			return CommandResult{}, ErrInvalidCommand
		}
		keys[tap.Key] = true
		in.recoverAfter = recovery.After
		inputs[i] = in
	}
	return s.commitCommands(ctx, inputs)
}

func (s *Service) commitCommands(ctx context.Context, inputs []commandTxInput) (CommandResult, error) {
	var result CommandResult
	err := s.repo.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		for i, in := range inputs {
			if i > 0 {
				cursor := result.CreatedAtMs
				in.recoverAfter = &cursor
			}
			next, err := s.applyCommandTx(ctx, tx, in)
			if err != nil {
				return err
			}
			if i > 0 && next.Replayed != result.Replayed {
				return ErrPreconditionFailed
			}
			result = next
		}
		return nil
	})
	if err != nil {
		return CommandResult{}, err
	}
	if !result.Replayed {
		s.publish(ctx, PublicChannel(result.BoutID), result.public())
	}
	return result, nil
}

func (s *Service) outsideDrift(clientAtMs, nowMs int64) bool {
	return clientAtMs < nowMs-s.maxPast.Milliseconds() || clientAtMs > nowMs+s.maxFuture.Milliseconds()
}

func (s *Service) validateClockRecovery(ctx context.Context, tx store.Tx, in commandTxInput, r *liveBout) error {
	at, cursor := in.cmd.ClientAtMs, *in.recoverAfter
	// A box timer may already have accrued time under a different jam history.
	// Never rewind the engine or clamp two delayed taps to that intervening action.
	if cursor < 0 || cursor > r.lastTs || at < r.game.LastCommandMs() ||
		at < in.receivedAtMs-(5*time.Minute).Milliseconds() || at > in.receivedAtMs+s.maxFuture.Milliseconds() {
		return ErrPreconditionFailed
	}
	if cursor == r.lastTs {
		return nil
	}
	events, err := tx.EventsSince(ctx, in.boutID, cursor, catchUpLimit)
	if err != nil {
		return err
	}
	if len(events) == 0 || events[len(events)-1].CreatedAtMs != r.lastTs || cursor != 0 && events[0].CreatedAtMs != cursor {
		return ErrPreconditionFailed
	}
	for _, ev := range events {
		if ev.CreatedAtMs == cursor {
			continue
		}
		switch permissions[ev.EventType].domain {
		case domainScore, domainPenalty:
		default:
			return ErrPreconditionFailed
		}
	}
	return nil
}

func (s *Service) applyCommandTx(ctx context.Context, tx store.Tx, in commandTxInput) (CommandResult, error) {
	bout, err := fenceBoutAndLease(ctx, tx, in.claims, in.boutID, in.lease)
	if err != nil {
		return CommandResult{}, err
	}
	now := s.now()
	var replayed CommandResult
	if ok, err := checkIdempotency(ctx, tx, in.boutID, in.scopedKey, in.requestHash, now, &replayed); err != nil || ok {
		replayed.Replayed = ok
		return replayed, err
	}
	at := in.cmd.ClientAtMs
	if in.recoverAfter == nil && at > 0 && s.outsideDrift(at, in.receivedAtMs) {
		return CommandResult{}, ErrDriftExceeded
	}
	r, err := loadBout(ctx, tx, bout)
	if err != nil {
		return CommandResult{}, err
	}
	if in.recoverAfter != nil {
		if err := s.validateClockRecovery(ctx, tx, in, r); err != nil {
			return CommandResult{}, err
		}
	}
	beforePhase := r.game.State().Phase
	applied := resolveAppliedCommand(in.cmd, now, r.game.LastCommandMs())
	// Strictly after the newest committed event, so the log and after_ts catch-up list commands in commit order even
	// within one millisecond.
	createdAtMs := max(now.UnixMilli(), r.lastTs+1)
	eventID := newUUIDv7(createdAtMs)
	audit := s.scoreAuditBefore(r.game, applied, in, eventID)
	activity := activityBefore(r.game, applied, in.claims)
	ids, err := applyToGame(r.game, applied)
	if err != nil {
		return CommandResult{}, mapApplyError(err)
	}
	activity.complete(r.game.State(), applied, ids)
	r.atMs = applied.AtMs
	if audit != nil {
		audit.AfterTotal = teamTotal(r.game, applied.Team)
		if err := insertAuditEvent(ctx, tx, store.ScoreAuditEvent, auditRowID(eventID), createdAtMs, in.claims, audit); err != nil {
			return CommandResult{}, err
		}
	}
	if err := persistCommandOutcome(ctx, tx, bout, commandOutcome{
		in: in, applied: applied, eventID: eventID, createdAtMs: createdAtMs,
		beforePhase: beforePhase, live: r, activity: activity,
	}); err != nil {
		return CommandResult{}, err
	}
	result := commandResult(in.boutID, eventID, createdAtMs, in.claims.Role, applied, ids, r.game)
	response, err := json.Marshal(result)
	if err != nil {
		return CommandResult{}, err
	}
	return result, tx.InsertIdempotency(ctx, in.boutID, store.IdempotencyRecord{Key: in.scopedKey, RequestHash: in.requestHash, ResponseJSON: string(response)})
}

// checkHNSOMembership re-checks on every request that the account an hnso token was minted for still owns the bout or
// is one of its Co-HNSOs, so removing a Co-HNSO ends their access now rather than when the 12 h token expires. The
// token names the account in DeviceID ("hnso:<user_id>"); anything else is not a token HNSOToken would have minted.
func checkHNSOMembership(ctx context.Context, tx store.Tx, claims Claims, bout store.Bout) error {
	userID, ok := strings.CutPrefix(claims.DeviceID, "hnso:")
	if !ok || userID == "" {
		return ErrInvalidToken
	}
	if userID == bout.OwnerID {
		return nil
	}
	member, err := tx.IsBoutCoHNSO(ctx, bout.ID, userID)
	if err != nil {
		return err
	}
	if !member {
		return ErrInvalidToken
	}
	return nil
}

func fenceBoutAndLease(ctx context.Context, tx store.Tx, claims Claims, boutID, lease string) (store.Bout, error) {
	var bout store.Bout
	var err error
	if claims.Role == RoleHNSO {
		bout, err = visibleBout(tx.LockBoutStatus(ctx, boutID))
	} else {
		bout, err = visibleBout(tx.Bout(ctx, boutID))
	}
	if errors.Is(err, store.ErrNotFound) {
		return store.Bout{}, ErrBoutNotFound
	}
	if err != nil {
		return store.Bout{}, err
	}
	if claims.Role == RoleHNSO {
		if err := checkHNSOMembership(ctx, tx, claims, bout); err != nil {
			return store.Bout{}, err
		}
	}
	if bout.Status == store.BoutFinal {
		return store.Bout{}, ErrBoutFinal
	}
	// The lease check precedes the idempotency lookup so a fenced device cannot read back cached responses.
	if lease != "" {
		row, err := tx.RoleLeaseForUpdate(ctx, boutID, lease)
		if errors.Is(err, store.ErrNotFound) {
			return store.Bout{}, ErrStaleLease
		}
		if err != nil {
			return store.Bout{}, err
		}
		if claims.Role != RoleHNSO && (row.ActiveDeviceID != claims.DeviceID || row.LeaseEpoch != claims.LeaseEpoch) {
			return store.Bout{}, ErrStaleLease
		}
	}
	return bout, nil
}

func checkIdempotency(ctx context.Context, tx store.Tx, boutID, scopedKey, requestHash string, now time.Time, result any) (bool, error) {
	rec, found, err := tx.Idempotency(ctx, boutID, scopedKey)
	if err != nil || !found || now.Sub(rec.CreatedAt) >= idempotencyTTL {
		return false, err
	}
	if subtle.ConstantTimeCompare([]byte(rec.RequestHash), []byte(requestHash)) != 1 {
		return false, ErrIdempotencyKeyReused
	}
	if err := json.Unmarshal([]byte(rec.ResponseJSON), result); err != nil {
		return false, err
	}
	return true, nil
}

func resolveAppliedCommand(cmd Command, now time.Time, lastCmdMs int64) Command {
	applied := cmd
	applied.ClientAtMs = 0
	applied.AtMs = cmd.ClientAtMs
	if applied.AtMs == 0 {
		applied.AtMs = now.UnixMilli()
	}
	// Commit order is the record: a tap stamped before the last accepted transition lands at that transition instead of
	// being refused, so a slow or slightly skewed station can never wedge the bout.
	applied.AtMs = max(applied.AtMs, lastCmdMs)
	return applied
}

func mapApplyError(err error) error {
	if errors.Is(err, ErrPreconditionFailed) || errors.Is(err, ErrInvalidCommand) || errors.Is(err, ErrUnknownCommand) {
		return err
	}
	return &RejectedError{Err: err}
}

type commandOutcome struct {
	activity    Activity
	in          commandTxInput
	applied     Command
	eventID     string
	createdAtMs int64
	beforePhase engine.GamePhase
	live        *liveBout
}

func persistCommandOutcome(ctx context.Context, tx store.Tx, bout store.Bout, out commandOutcome) error {
	payload, err := json.Marshal(recordedCommand{Command: out.applied, Activity: out.activity})
	if err != nil {
		return err
	}
	if err := tx.InsertEvent(ctx, store.Event{
		BoutID: bout.ID, CreatedAtMs: out.createdAtMs, EventID: out.eventID,
		ActorName: out.in.claims.OfficialName, ActorRole: out.in.claims.Role,
		EventType: out.applied.Type, PayloadJSON: string(payload),
	}); err != nil {
		return err
	}
	if err := out.live.persist(ctx, tx, bout.ID); err != nil {
		return err
	}
	if out.in.perm.domain == domainClock || out.in.claims.Role == RoleHNSO || out.live.game.State().Phase != out.beforePhase {
		return updateSummary(ctx, tx, bout, out.live.game)
	}
	return nil
}

func updateSummary(ctx context.Context, tx store.Tx, bout store.Bout, game *engine.Game) error {
	st := game.State()
	status := bout.Status
	if status == store.BoutScheduled && st.Phase != engine.PhaseScheduled {
		status = store.BoutLive
	}
	if err := tx.UpdateBoutSummary(ctx, bout.ID, store.BoutSummary{
		Status: status, CurrentPeriod: st.Period, CurrentJam: st.Jam, InJam: st.Phase == engine.PhaseJam,
		InOvertime: st.InOvertime, InSuddenScore: st.InSuddenScoring,
	}); err != nil {
		return err
	}
	for i, id := range []string{bout.HomeTeamID, bout.AwayTeamID} {
		t := st.Teams[i]
		if err := tx.UpdateBoutTeam(ctx, bout.ID, store.BoutTeam{TeamID: id, TimeoutsLeft: t.TimeoutsLeft, ReviewsLeft: t.ReviewsLeft}); err != nil {
			return err
		}
	}
	return nil
}

func commandResult(boutID, eventID string, createdAtMs int64, role string, cmd Command, ids createdIDs, game *engine.Game) CommandResult {
	result := CommandResult{
		BoutID: boutID, EventID: eventID, CreatedAtMs: createdAtMs, Type: cmd.Type, ActorRole: role, AtMs: cmd.AtMs,
		State: snapshot(game, cmd.AtMs),
	}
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
	p, ok := permissions[cmd.Type]
	if !ok {
		return createdIDs{}, ErrUnknownCommand
	}
	team, _ := parseTeam(cmd.Team)
	jam := engine.JamID{Period: cmd.Period, Number: cmd.Jam}
	switch p.domain {
	case domainClock:
		return createdIDs{}, applyClockCommand(g, cmd, jam, team)
	case domainScore:
		return createdIDs{}, applyScoreCommand(g, cmd, jam, team)
	case domainLineup, domainPenalty, domainNone:
		return applyRosterPenaltyCommand(g, cmd, jam, team)
	case domainBox:
		return applyBoxCommand(g, cmd, team)
	default:
		return createdIDs{}, ErrUnknownCommand
	}
}

func applyClockCommand(g *engine.Game, cmd Command, jam engine.JamID, team engine.TeamSide) error {
	at := cmd.AtMs
	value := boolArg(cmd.Value)
	switch cmd.Type {
	case "commit_clock_expiry":
		return commitClockExpiry(g, cmd)
	case "start_jam":
		return g.StartJam(at)
	case "end_jam":
		return g.EndJam(at)
	case "end_period":
		return g.EndPeriod(at)
	case "start_overtime":
		return g.StartOvertime(at)
	case "set_sudden_scoring":
		return g.SetSuddenScoring(at, value)
	case "start_additional_jam":
		return g.StartAdditionalJam(at)
	case "clock_undo":
		return g.ClockUndo(at)
	case "start_official_timeout":
		return g.StartOfficialTimeout(at)
	case "end_timeout":
		return g.EndTimeout(at)
	case "set_period_clock":
		return g.SetPeriodClock(at, int64Arg(cmd.RemainingMs))
	case "set_next_jam_clock":
		return g.SetNextJamClock(at, int64Arg(cmd.RemainingMs))
	case "set_injury_continuation_upcoming":
		return g.SetInjuryContinuationUpcoming(at, value)
	case "start_team_timeout":
		if cmd.RequesterSkaterID != "" {
			return g.StartTeamTimeoutFor(at, team, cmd.RequesterSkaterID)
		}
		return g.StartTeamTimeout(at, team)
	case "start_official_review":
		if cmd.RequesterSkaterID != "" {
			return g.StartOfficialReviewFor(at, team, cmd.RequesterSkaterID)
		}
		return g.StartOfficialReview(at, team)
	case "use_official_review_as_timeout":
		if cmd.RequesterSkaterID != "" {
			return g.UseOfficialReviewAsTimeoutFor(at, team, cmd.RequesterSkaterID)
		}
		return g.UseOfficialReviewAsTimeout(at, team)
	case "set_official_review_retained":
		return g.SetOfficialReviewRetained(at, team, value)
	case "set_injury":
		return g.SetInjury(at, jam, team, value)
	default:
		return ErrUnknownCommand
	}
}

func applyScoreCommand(g *engine.Game, cmd Command, jam engine.JamID, team engine.TeamSide) error {
	at := cmd.AtMs
	value := boolArg(cmd.Value)
	points := engine.TripScore{BeforeStarPass: cmd.Points.BeforeStarPass, AfterStarPass: cmd.Points.AfterStarPass}
	switch cmd.Type {
	case "set_lead":
		return g.SetLead(jam, team, value)
	case "set_lost":
		return g.SetLost(jam, team, value)
	case "advance_trip":
		return g.AdvanceTrip(jam, team, cmd.Trip)
	case "record_star_pass":
		return g.RecordStarPass(jam, team, cmd.Trip)
	case "clear_star_pass":
		return g.ClearStarPass(jam, team)
	case "remove_scoring_trip":
		return g.RemoveScoringTrip(jam, team, cmd.Trip)
	case "set_trip_score":
		return g.SetTripScore(jam, team, cmd.Trip, points)
	case "correct_trip_score":
		return g.CorrectTripScore(at, jam, team, cmd.Trip, points)
	case "set_calloff":
		return g.SetCalloff(at, jam, team, value)
	case "set_scoresheet_injury":
		return g.SetScoresheetInjury(at, jam, team, value)
	default:
		return ErrUnknownCommand
	}
}

func applyRosterPenaltyCommand(g *engine.Game, cmd Command, jam engine.JamID, team engine.TeamSide) (createdIDs, error) {
	at := cmd.AtMs
	var ids createdIDs
	var err error
	switch cmd.Type {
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
	case "edit_penalty":
		pn, _ := strconv.Atoi(cmd.PenaltyID)
		ids.penalty, err = engine.PenaltyID(pn), g.EditPenalty(at, engine.PenaltyID(pn), team, cmd.SkaterID, cmd.Code, jam)
	case "remove_penalty":
		pn, _ := strconv.Atoi(cmd.PenaltyID)
		ids.penalty, err = engine.PenaltyID(pn), g.RemovePenalty(at, engine.PenaltyID(pn))
	case "record_skater_injury":
		err = g.RecordSkaterInjury(at, jam, team, cmd.SkaterID, boolArg(cmd.Value))
	case "remove_skater_from_play":
		err = g.RemoveSkaterFromPlay(at, team, cmd.SkaterID, cmd.Reason)
	case "restore_skater_to_play":
		err = g.RestoreSkaterToPlay(at, team, cmd.SkaterID)
	default:
		return ids, ErrUnknownCommand
	}
	return ids, err
}

func applyBoxCommand(g *engine.Game, cmd Command, team engine.TeamSide) (createdIDs, error) {
	at := cmd.AtMs
	value := boolArg(cmd.Value)
	n, _ := strconv.Atoi(cmd.BoxTripID)
	bt := engine.BoxTripID(n)
	var ids createdIDs
	var err error
	switch cmd.Type {
	case "start_box_trip":
		if cmd.Role != "" && cmd.Role != string(engine.RoleJammer) && cmd.Role != string(engine.RoleBlocker) {
			return ids, ErrInvalidCommand
		}
		ids.boxTrip, err = g.StartBoxTripWithRole(at, team, cmd.SkaterID, cmd.Penalties, engine.SkaterRole(cmd.Role))
	case "add_box_trip_penalty":
		ids.boxTrip, err = bt, g.AddBoxTripPenalty(at, bt)
	case "force_seat_box_trip":
		ids.boxTrip, err = bt, g.ForceSeatBoxTrip(at, bt)
	case "set_box_trip_role":
		ids.boxTrip, err = bt, g.SetBoxTripRole(at, bt, engine.SkaterRole(cmd.Role))
	case "remove_box_trip_penalty":
		ids.boxTrip, err = bt, g.RemoveBoxTripPenalty(at, bt)
	case "set_box_trip_timing_stopped":
		ids.boxTrip, err = bt, g.SetBoxTripTimingStopped(at, bt, value)
	case "set_box_trip_standing":
		ids.boxTrip, err = bt, g.SetBoxTripStanding(at, bt, value)
	case "substitute_box_trip":
		ids.boxTrip, err = bt, g.SubstituteBoxTrip(at, bt, cmd.SkaterID)
	case "end_box_trip":
		ids.boxTrip, err = bt, g.EndBoxTrip(at, bt)
	default:
		return ids, ErrUnknownCommand
	}
	return ids, err
}

// commitClockExpiry records the SBO worker's observation that the jam clock ran out. The (expected_period, expected_jam)
// precondition drops a stale expiry from an outbox that replays after the jam already ended; period expiry needs no
// event because the engine realizes it lazily.
func commitClockExpiry(g *engine.Game, cmd Command) error {
	st := g.State()
	if st.Period != cmd.ExpectedPeriod || st.Jam != cmd.ExpectedJam {
		return ErrPreconditionFailed
	}
	if st.Phase != engine.PhaseJam {
		return nil
	}
	jc := st.JamClock
	if !jc.Running || !jc.CountDown {
		return ErrPreconditionFailed
	}
	expiryMs := jc.StartedAtServerMs + jc.BaseMs
	if expiryMs > cmd.AtMs {
		return ErrPreconditionFailed
	}
	return g.EndJam(max(expiryMs, g.LastCommandMs()))
}
