package service

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/big"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"jamline/internal/engine"
	"jamline/internal/store"
)

var (
	ErrTooManyOpenBouts      = errors.New("this account already has the maximum number of open bouts; finalize one first")
	ErrTooManyTeams          = errors.New("this account already has the maximum number of saved teams; delete one first")
	ErrTooManySponsors       = errors.New("this account already has the maximum number of sponsors; delete one first")
	ErrTooManySponsorUploads = errors.New("too many sponsor upload requests; wait before trying again")
	ErrTeamInUse             = errors.New("team is used by an existing bout; delete that bout first")
	ErrBoutStarted           = errors.New("the bout has started; its ruleset can no longer change")
)

// Per-owner caps bound DB rows and S3 presigned uploads so one free account cannot run up shared hosting spend.
const (
	maxOpenBoutsPerOwner       = 20
	maxTeamsPerOwner           = 50
	maxSponsorsPerOwner        = 30
	maxSponsorUploadsPerWindow = 15
	sponsorUploadWindow        = 10 * time.Minute
	maxSavedRosterSize         = 64
	maxShortCodeAttempts       = 5
)

// LeaseRoles are the single-device stations pre-seeded for every bout; hnso bypasses the single-device lock and jt is opt-in (read-only until claimed).
var LeaseRoles = []string{RoleSBO, RoleJT, RoleSK, RoleSK1, RoleSK2, RolePLT, RolePLT1, RolePLT2, RolePT, RolePT1, RolePT2, RolePBT}

var (
	colorHex  = regexp.MustCompile(`^#[0-9A-Fa-f]{6}$`)
	eventDate = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)
	boutKey   = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
)

type SkaterInput struct {
	ID     string `json:"skater_id,omitempty"`
	Number string `json:"number"`
	Name   string `json:"name"`
}

type TeamInput struct {
	Name     string        `json:"name"`
	ColorHex string        `json:"color_hex"`
	Skaters  []SkaterInput `json:"skaters"`
}

type TeamView struct {
	ID       string        `json:"team_id"`
	Name     string        `json:"name"`
	ColorHex string        `json:"color_hex"`
	Skaters  []SkaterInput `json:"skaters"`
}

func cleanText(s string, maxLen int) (string, bool) {
	s = strings.TrimSpace(s)
	return s, len(s) <= maxLen
}

func validSkaters(in []SkaterInput, maxRoster int) ([]store.Skater, bool) {
	if len(in) > maxRoster {
		return nil, false
	}
	numbers := map[string]bool{}
	out := make([]store.Skater, 0, len(in))
	for _, sk := range in {
		num, ok1 := cleanText(sk.Number, 4)
		name, ok2 := cleanText(sk.Name, 64)
		if !ok1 || !ok2 || num == "" || numbers[num] {
			return nil, false
		}
		numbers[num] = true
		id := sk.ID
		if id == "" {
			id = "s_" + randomHex(8)
		} else if !boutKey.MatchString(id) {
			return nil, false
		}
		out = append(out, store.Skater{ID: id, Number: num, Name: name})
	}
	return out, true
}

func teamView(t store.Team, skaters []store.Skater) TeamView {
	v := TeamView{ID: t.ID, Name: t.Name, ColorHex: t.ColorHex, Skaters: make([]SkaterInput, len(skaters))}
	for i, sk := range skaters {
		v.Skaters[i] = SkaterInput{ID: sk.ID, Number: sk.Number, Name: sk.Name}
	}
	return v
}

func (s *Service) CreateTeam(ctx context.Context, sess Session, in TeamInput) (TeamView, error) {
	name, ok := cleanText(in.Name, 64)
	if !ok || name == "" {
		return TeamView{}, ErrInvalidInput
	}
	if in.ColorHex == "" {
		in.ColorHex = "#1E293B"
	}
	if !colorHex.MatchString(in.ColorHex) {
		return TeamView{}, ErrInvalidInput
	}
	skaters, ok := validSkaters(in.Skaters, maxSavedRosterSize)
	if !ok {
		return TeamView{}, ErrInvalidInput
	}
	team := store.Team{ID: "t_" + randomHex(8), OwnerID: sess.UserID, Name: name, ColorHex: in.ColorHex}
	err := s.repo.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		teams, err := tx.TeamsByOwner(ctx, sess.UserID)
		if err != nil {
			return err
		}
		if len(teams) >= maxTeamsPerOwner {
			return ErrTooManyTeams
		}
		if err := tx.InsertTeam(ctx, team); err != nil {
			return err
		}
		return tx.ReplaceSkaters(ctx, team.ID, skaters)
	})
	if err != nil {
		return TeamView{}, err
	}
	return teamView(team, skaters), nil
}

func ownedTeam(ctx context.Context, tx store.Tx, sess Session, teamID string) (store.Team, error) {
	t, err := tx.Team(ctx, teamID)
	if errors.Is(err, store.ErrNotFound) || err == nil && t.OwnerID != sess.UserID {
		return store.Team{}, ErrNotFound
	}
	return t, err
}

// ReplaceRoster rewrites a team's saved roster; bouts already created keep the roster they were seeded with.
func (s *Service) ReplaceRoster(ctx context.Context, sess Session, teamID string, in []SkaterInput) (TeamView, error) {
	skaters, ok := validSkaters(in, maxSavedRosterSize)
	if !ok {
		return TeamView{}, ErrInvalidInput
	}
	var view TeamView
	err := s.repo.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		t, err := ownedTeam(ctx, tx, sess, teamID)
		if err != nil {
			return err
		}
		view = teamView(t, skaters)
		return tx.ReplaceSkaters(ctx, teamID, skaters)
	})
	return view, err
}

func (s *Service) UpdateTeam(ctx context.Context, sess Session, teamID string, in TeamInput) (TeamView, error) {
	name, ok := cleanText(in.Name, 64)
	if !ok || name == "" {
		return TeamView{}, ErrInvalidInput
	}
	if in.ColorHex != "" && !colorHex.MatchString(in.ColorHex) {
		return TeamView{}, ErrInvalidInput
	}
	var skaters []store.Skater
	replaceRoster := in.Skaters != nil
	if replaceRoster {
		var valid bool
		skaters, valid = validSkaters(in.Skaters, maxSavedRosterSize)
		if !valid {
			return TeamView{}, ErrInvalidInput
		}
	}
	var view TeamView
	err := s.repo.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		t, err := ownedTeam(ctx, tx, sess, teamID)
		if err != nil {
			return err
		}
		color := in.ColorHex
		if color == "" {
			color = t.ColorHex
		}
		if err := tx.UpdateTeam(ctx, sess.UserID, teamID, name, color); err != nil {
			return err
		}
		t.Name, t.ColorHex = name, color
		if replaceRoster {
			if err := tx.ReplaceSkaters(ctx, teamID, skaters); err != nil {
				return err
			}
			view = teamView(t, skaters)
			return nil
		}
		existing, err := tx.Skaters(ctx, teamID)
		if err != nil {
			return err
		}
		view = teamView(t, existing)
		return nil
	})
	return view, err
}

func (s *Service) Teams(ctx context.Context, sess Session) ([]TeamView, error) {
	var out []TeamView
	err := s.repo.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		out = []TeamView{}
		teams, err := tx.TeamsByOwner(ctx, sess.UserID)
		if err != nil {
			return err
		}
		all, err := tx.SkatersByOwner(ctx, sess.UserID)
		if err != nil {
			return err
		}
		byTeam := make(map[string][]store.Skater, len(teams))
		for _, sk := range all {
			byTeam[sk.TeamID] = append(byTeam[sk.TeamID], sk)
		}
		for _, t := range teams {
			out = append(out, teamView(t, byTeam[t.ID]))
		}
		return nil
	})
	return out, err
}

func (s *Service) DeleteTeam(ctx context.Context, sess Session, teamID string) error {
	return s.repo.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		if _, err := ownedTeam(ctx, tx, sess, teamID); err != nil {
			return err
		}
		inUse, err := tx.TeamInUseByBout(ctx, sess.UserID, teamID)
		if err != nil {
			return err
		}
		if inUse {
			return ErrTeamInUse
		}
		return tx.DeleteTeam(ctx, sess.UserID, teamID)
	})
}

type BoutInput struct {
	HomeTeamID      string          `json:"home_team_id"`
	AwayTeamID      string          `json:"away_team_id"`
	Title           string          `json:"title"`
	Venue           string          `json:"venue"`
	EventDate       string          `json:"event_date"`
	SanctioningBody string          `json:"sanctioning_body"`
	RulesetID       string          `json:"ruleset_id"`
	RulesetOverride json.RawMessage `json:"ruleset_overrides,omitempty"`
	SponsorIDs      []string        `json:"sponsor_ids,omitempty"`
}

type BoutUpdateInput struct {
	Title           string    `json:"title"`
	Venue           string    `json:"venue"`
	EventDate       string    `json:"event_date"`
	SanctioningBody string    `json:"sanctioning_body"`
	SponsorIDs      *[]string `json:"sponsor_ids,omitempty"`
	// RulesetID and RulesetOverride replace the ruleset only while the bout is still scheduled; overrides alone keep the current id.
	RulesetID       *string         `json:"ruleset_id,omitempty"`
	RulesetOverride json.RawMessage `json:"ruleset_overrides,omitempty"`
}

type BoutView struct {
	ID              string          `json:"bout_id"`
	ShortCode       string          `json:"short_code"`
	JoinPIN         string          `json:"join_pin"`
	HomeTeamID      string          `json:"home_team_id"`
	AwayTeamID      string          `json:"away_team_id"`
	Title           string          `json:"title"`
	Venue           string          `json:"venue"`
	EventDate       string          `json:"event_date,omitempty"`
	SanctioningBody string          `json:"sanctioning_body"`
	RulesetID       string          `json:"ruleset_id"`
	Ruleset         *engine.Ruleset `json:"ruleset,omitempty"`
	Status          string          `json:"status"`
	CreatedAt       string          `json:"created_at"`
	Shared          bool            `json:"shared,omitempty"`
	SponsorIDs      []string        `json:"sponsor_ids,omitempty"`
}

type CoHNSOView struct {
	UserID    string `json:"user_id"`
	Username  string `json:"username"`
	CreatedAt string `json:"created_at"`
}

func boutView(b store.Bout) BoutView {
	v := BoutView{
		ID: b.ID, ShortCode: b.ShortCode, JoinPIN: b.JoinPIN, HomeTeamID: b.HomeTeamID, AwayTeamID: b.AwayTeamID, Title: b.Title,
		Venue: b.Venue, EventDate: b.EventDate, SanctioningBody: b.SanctioningBody, RulesetID: b.RulesetID, Status: b.Status,
		CreatedAt: b.CreatedAt.UTC().Format(time.RFC3339),
	}
	if rules, err := loadRules(b); err == nil {
		v.Ruleset = &rules
	}
	return v
}

// Short codes skip 0/O/1/I/L so a code read off an arena screen or a printed QR caption cannot be mistyped.
const shortCodeAlphabet = "23456789ABCDEFGHJKMNPQRSTUVWXYZ"

func newShortCode() string {
	var b strings.Builder
	for range 6 {
		n, _ := rand.Int(rand.Reader, big.NewInt(int64(len(shortCodeAlphabet))))
		b.WriteByte(shortCodeAlphabet[n.Int64()])
	}
	return b.String()
}

func newJoinPIN() string {
	n, _ := rand.Int(rand.Reader, big.NewInt(1_000_000))
	return leftPad(n.String(), 6)
}

func leftPad(s string, n int) string {
	return strings.Repeat("0", max(0, n-len(s))) + s
}

func rulesetPresets() []engine.RulesetPreset {
	return engine.RulesetPresets()
}

// buildRuleset resolves the preset, or the standard root ruleset for a custom id, and applies data-driven overrides; the engine validates the result.
func buildRuleset(rulesetID string, override json.RawMessage) (engine.Ruleset, string, error) {
	if rulesetID == "" {
		rulesetID = engine.StandardFlatTrackPresetID
	}
	if !boutKey.MatchString(rulesetID) {
		return engine.Ruleset{}, "", ErrInvalidInput
	}
	rules, err := engine.ResolveRuleset(rulesetID, override)
	if err != nil {
		// The 400 names the failing field (or unknown key) so the editor can tell the Head NSO what to fix.
		return engine.Ruleset{}, "", fmt.Errorf("%w: %w", ErrInvalidInput, err)
	}
	rulesJSON, err := json.Marshal(rules)
	if err != nil {
		return engine.Ruleset{}, "", err
	}
	return rules, string(rulesJSON), nil
}

type parsedBoutInput struct {
	title, venue, body, rulesetID string
	rules                         engine.Ruleset
	rulesJSON                     string
}

func parseBoutInput(in BoutInput) (parsedBoutInput, error) {
	title, ok1 := cleanText(in.Title, 120)
	venue, ok2 := cleanText(in.Venue, 120)
	body, ok3 := cleanText(in.SanctioningBody, 64)
	if !ok1 || !ok2 || !ok3 || in.HomeTeamID == "" || in.HomeTeamID == in.AwayTeamID ||
		in.EventDate != "" && !eventDate.MatchString(in.EventDate) || len(in.SponsorIDs) > 50 {
		return parsedBoutInput{}, ErrInvalidInput
	}
	if in.EventDate != "" {
		if _, err := time.Parse(time.DateOnly, in.EventDate); err != nil {
			return parsedBoutInput{}, ErrInvalidInput
		}
	}
	rules, rulesJSON, err := buildRuleset(in.RulesetID, in.RulesetOverride)
	if err != nil {
		return parsedBoutInput{}, err
	}
	rulesetID := cmp.Or(in.RulesetID, engine.StandardFlatTrackPresetID)
	return parsedBoutInput{
		title: title, venue: venue, body: body, rulesetID: rulesetID, rules: rules, rulesJSON: rulesJSON,
	}, nil
}

// CreateBout seeds the bout, both bout_teams rows, all seven station leases (no device, epoch 1), and one set_team_roster
// event per side from the owner's saved rosters, in one transaction.
func (s *Service) CreateBout(ctx context.Context, sess Session, in BoutInput) (BoutView, error) {
	parsed, err := parseBoutInput(in)
	if err != nil {
		return BoutView{}, err
	}
	var bout store.Bout
	for attempt := range maxShortCodeAttempts {
		err = s.repo.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
			bout = store.Bout{
				ID: "b_" + randomHex(10), ShortCode: newShortCode(), JoinPIN: newJoinPIN(), OwnerID: sess.UserID,
				HomeTeamID: in.HomeTeamID, AwayTeamID: in.AwayTeamID, Title: parsed.title, Venue: parsed.venue,
				EventDate: in.EventDate, SanctioningBody: parsed.body, RulesetID: parsed.rulesetID,
				RulesetJSON: parsed.rulesJSON, Status: store.BoutScheduled, CreatedAt: s.now(),
			}
			return s.createBoutTx(ctx, tx, sess, in, parsed.rules, bout)
		})
		if errors.Is(err, store.ErrDuplicateShortCode) && attempt < maxShortCodeAttempts-1 {
			continue
		}
		if err != nil {
			return BoutView{}, err
		}
		return boutView(bout), nil
	}
	return BoutView{}, err
}

func (s *Service) createBoutTx(ctx context.Context, tx store.Tx, sess Session, in BoutInput, rules engine.Ruleset, bout store.Bout) error {
	if err := checkOpenBoutQuota(ctx, tx, sess.UserID); err != nil {
		return err
	}
	rosters, err := loadAndInsertBoutTeams(ctx, tx, sess, bout.ID, in.HomeTeamID, in.AwayTeamID, rules)
	if err != nil {
		return err
	}
	sponsorIDs := uniqueIDs(in.SponsorIDs)
	for _, id := range sponsorIDs {
		if _, err := tx.Sponsor(ctx, sess.UserID, id); err != nil {
			return ErrNotFound
		}
	}
	if err := tx.InsertBout(ctx, bout); err != nil {
		return err
	}
	for _, role := range LeaseRoles {
		if err := tx.InsertRoleLease(ctx, bout.ID, store.RoleLease{Role: role, LeaseEpoch: 1}); err != nil {
			return err
		}
	}
	if len(sponsorIDs) > 0 {
		if err := tx.ReplaceBoutSponsors(ctx, bout.ID, sess.UserID, sponsorIDs); err != nil {
			return err
		}
	}
	return s.seedInitialBoutState(ctx, tx, bout, rules, rosters)
}

func checkOpenBoutQuota(ctx context.Context, tx store.Tx, userID string) error {
	existing, err := tx.BoutsByOwner(ctx, userID)
	if err != nil {
		return err
	}
	open := 0
	for _, b := range existing {
		if b.Status != store.BoutFinal && b.Status != store.BoutDeleting {
			open++
		}
	}
	if open >= maxOpenBoutsPerOwner {
		return ErrTooManyOpenBouts
	}
	return nil
}

func loadAndInsertBoutTeams(ctx context.Context, tx store.Tx, sess Session, boutID, homeID, awayID string, rules engine.Ruleset) (map[string][]RosterSkater, error) {
	rosters := map[string][]RosterSkater{}
	for _, side := range []struct{ id, side string }{{homeID, "home"}, {awayID, "away"}} {
		if _, err := ownedTeam(ctx, tx, sess, side.id); err != nil {
			return nil, err
		}
		skaters, err := tx.Skaters(ctx, side.id)
		if err != nil {
			return nil, err
		}
		for _, sk := range skaters {
			rosters[side.side] = append(rosters[side.side], RosterSkater{ID: sk.ID, Number: sk.Number, Name: sk.Name})
		}
		if err := tx.InsertBoutTeam(ctx, boutID, store.BoutTeam{
			TeamID: side.id, Side: side.side, TimeoutsLeft: rules.TeamTimeouts, ReviewsLeft: rules.OfficialReviewsPerPeriod,
		}); err != nil {
			return nil, err
		}
	}
	return rosters, nil
}

func (s *Service) seedInitialBoutState(ctx context.Context, tx store.Tx, bout store.Bout, rules engine.Ruleset, rosters map[string][]RosterSkater) error {
	game, err := engine.NewGame(rules)
	if err != nil {
		return err
	}
	nowMs := s.now().UnixMilli()
	for _, side := range []string{"home", "away"} {
		if len(rosters[side]) == 0 {
			continue
		}
		cmd := Command{Type: "set_team_roster", Team: side, Roster: rosters[side], AtMs: nowMs}
		if _, err := applyToGame(game, cmd); err != nil {
			return &RejectedError{Err: err}
		}
		payload, _ := json.Marshal(cmd)
		nowMs++
		if err := tx.InsertEvent(ctx, store.Event{
			BoutID: bout.ID, CreatedAtMs: nowMs, EventID: newUUIDv7(nowMs), ActorName: "Head NSO", ActorRole: RoleHNSO,
			EventType: cmd.Type, PayloadJSON: string(payload),
		}); err != nil {
			return err
		}
	}
	seeded := &liveBout{game: game, atMs: nowMs}
	return seeded.persist(ctx, tx, bout.ID)
}

// StateDelta is the public fan-out for a state change that appends no event, such as a ruleset swap before the first
// jam. It carries no type, so consoles replace their state without treating it as a command.
type StateDelta struct {
	BoutID      string   `json:"bout_id"`
	LastEventTs int64    `json:"last_event_ts"`
	State       Snapshot `json:"state"`
}

// replaceBoutRuleset re-seeds the clocks and timeout allowances of a scheduled bout from a new ruleset, keeping its rosters.
// The returned delta is what to publish once the transaction commits.
func replaceBoutRuleset(ctx context.Context, tx store.Tx, b *store.Bout, in BoutUpdateInput, nowMs int64) (StateDelta, error) {
	rulesetID := b.RulesetID
	if in.RulesetID != nil {
		rulesetID = cmp.Or(*in.RulesetID, engine.StandardFlatTrackPresetID)
	}
	rules, rulesJSON, err := buildRuleset(rulesetID, in.RulesetOverride)
	if err != nil {
		return StateDelta{}, err
	}
	if b.Status != store.BoutScheduled {
		return StateDelta{}, ErrBoutStarted
	}
	live, err := loadBout(ctx, tx, *b)
	if err != nil {
		return StateDelta{}, err
	}
	if err := live.game.ReplaceRules(rules); errors.Is(err, engine.ErrInvalidTransition) {
		return StateDelta{}, ErrBoutStarted
	} else if err != nil {
		return StateDelta{}, fmt.Errorf("%w: %w", ErrInvalidInput, err)
	}
	if err := tx.UpdateBoutRuleset(ctx, b.ID, rulesetID, rulesJSON); err != nil {
		return StateDelta{}, err
	}
	b.RulesetID, b.RulesetJSON = rulesetID, rulesJSON
	if err := live.persist(ctx, tx, b.ID); err != nil {
		return StateDelta{}, err
	}
	st := live.game.State()
	for i, id := range []string{b.HomeTeamID, b.AwayTeamID} {
		if err := tx.UpdateBoutTeam(ctx, b.ID, store.BoutTeam{TeamID: id, TimeoutsLeft: st.Teams[i].TimeoutsLeft, ReviewsLeft: st.Teams[i].ReviewsLeft}); err != nil {
			return StateDelta{}, err
		}
	}
	return StateDelta{BoutID: b.ID, LastEventTs: live.lastTs, State: snapshot(live.game, max(nowMs, live.game.LastCommandMs()))}, nil
}

func ownedBout(ctx context.Context, tx store.Tx, sess Session, boutID string, lock bool) (store.Bout, error) {
	var b store.Bout
	var err error
	if lock {
		b, err = visibleBout(tx.LockBoutStatus(ctx, boutID))
	} else {
		b, err = visibleBout(tx.Bout(ctx, boutID))
	}
	if errors.Is(err, store.ErrNotFound) {
		return store.Bout{}, ErrNotFound
	}
	if err != nil {
		return store.Bout{}, err
	}
	if b.OwnerID == sess.UserID {
		return b, nil
	}
	ok, err := tx.IsBoutCoHNSO(ctx, boutID, sess.UserID)
	if err != nil {
		return store.Bout{}, err
	}
	if !ok {
		return store.Bout{}, ErrNotFound
	}
	return b, nil
}

func (s *Service) Bouts(ctx context.Context, sess Session) ([]BoutView, error) {
	var out []BoutView
	err := s.repo.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		out = []BoutView{}
		owned, err := tx.BoutsByOwner(ctx, sess.UserID)
		if err != nil {
			return err
		}
		shared, err := tx.BoutsByCoHNSO(ctx, sess.UserID)
		if err != nil {
			return err
		}
		seen := make(map[string]bool, len(owned)+len(shared))
		all := make([]store.Bout, 0, len(owned)+len(shared))
		for _, b := range owned {
			seen[b.ID] = true
			all = append(all, b)
		}
		for _, b := range shared {
			if !seen[b.ID] {
				seen[b.ID] = true
				all = append(all, b)
			}
		}
		all = slices.DeleteFunc(all, isDeleting)
		slices.SortFunc(all, func(a, b store.Bout) int {
			if cmp := b.CreatedAt.Compare(a.CreatedAt); cmp != 0 {
				return cmp
			}
			return strings.Compare(a.ID, b.ID)
		})
		ids := make([]string, len(all))
		for i, b := range all {
			ids[i] = b.ID
		}
		sponsors, err := tx.BoutSponsorIDsFor(ctx, ids)
		if err != nil {
			return err
		}
		for _, b := range all {
			v := boutView(b)
			v.Shared = b.OwnerID != sess.UserID
			v.SponsorIDs = []string{}
			if ids := sponsors[b.ID]; len(ids) > 0 {
				v.SponsorIDs = ids
			}
			out = append(out, v)
		}
		return nil
	})
	return out, err
}

func (s *Service) Bout(ctx context.Context, sess Session, boutID string) (BoutView, error) {
	var v BoutView
	err := s.repo.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		b, err := ownedBout(ctx, tx, sess, boutID, false)
		if err != nil {
			return err
		}
		sponsorIDs, err := tx.BoutSponsorIDs(ctx, b.ID)
		if err != nil {
			return err
		}
		v = boutView(b)
		v.Shared = b.OwnerID != sess.UserID
		v.SponsorIDs = sponsorIDs
		return nil
	})
	return v, err
}

// uniqueIDs drops repeated ids anywhere in the list, keeping each first occurrence so the caller's order survives;
// a repeat would otherwise hit the (bout_id, sponsor_id) primary key.
func uniqueIDs(ids []string) []string {
	seen := make(map[string]struct{}, len(ids))
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}

func updatedBoutSponsors(ctx context.Context, tx store.Tx, sess Session, boutID string, ids *[]string) ([]string, error) {
	if ids == nil {
		return tx.BoutSponsorIDs(ctx, boutID)
	}
	dedup := uniqueIDs(*ids)
	for _, id := range dedup {
		if _, err := tx.Sponsor(ctx, sess.UserID, id); err != nil {
			return nil, ErrNotFound
		}
	}
	if err := tx.ReplaceBoutSponsors(ctx, boutID, sess.UserID, dedup); err != nil {
		return nil, err
	}
	return dedup, nil
}

func cleanBoutUpdate(in BoutUpdateInput) (title, venue, body string, err error) {
	title, ok1 := cleanText(in.Title, 120)
	venue, ok2 := cleanText(in.Venue, 120)
	body, ok3 := cleanText(in.SanctioningBody, 64)
	if !ok1 || !ok2 || !ok3 || (in.EventDate != "" && !eventDate.MatchString(in.EventDate)) {
		return "", "", "", ErrInvalidInput
	}
	if in.EventDate != "" {
		if _, err := time.Parse(time.DateOnly, in.EventDate); err != nil {
			return "", "", "", ErrInvalidInput
		}
	}
	if in.SponsorIDs != nil && len(*in.SponsorIDs) > 50 {
		return "", "", "", ErrInvalidInput
	}
	return title, venue, body, nil
}

func (s *Service) UpdateBout(ctx context.Context, sess Session, boutID string, in BoutUpdateInput) (BoutView, error) {
	title, venue, body, err := cleanBoutUpdate(in)
	if err != nil {
		return BoutView{}, err
	}
	var v BoutView
	var rulesDelta *StateDelta
	err = s.repo.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		rulesDelta = nil
		changesRules := in.RulesetID != nil || len(in.RulesetOverride) > 0
		b, err := ownedBout(ctx, tx, sess, boutID, changesRules)
		if err != nil {
			return err
		}
		if changesRules {
			delta, err := replaceBoutRuleset(ctx, tx, &b, in, s.now().UnixMilli())
			if err != nil {
				return err
			}
			rulesDelta = &delta
		}
		if err := tx.UpdateBout(ctx, boutID, title, venue, in.EventDate, body); err != nil {
			return err
		}
		b.Title, b.Venue, b.EventDate, b.SanctioningBody = title, venue, in.EventDate, body
		sponsorIDs, err := updatedBoutSponsors(ctx, tx, sess, boutID, in.SponsorIDs)
		if err != nil {
			return err
		}
		v = boutView(b)
		v.Shared = b.OwnerID != sess.UserID
		v.SponsorIDs = sponsorIDs
		return nil
	})
	if err == nil && rulesDelta != nil {
		// Open scoreboards and consoles still show the old clocks and allowances until they see the new state.
		s.publish(ctx, PublicChannel(boutID), *rulesDelta)
	}
	return v, err
}

// readyStatsbookKey is the stored export object to remove with its bout, or "" when none is ready.
func readyStatsbookKey(ctx context.Context, tx store.Tx, boutID string) (string, error) {
	exp, err := tx.StatsbookExport(ctx, boutID)
	if errors.Is(err, store.ErrNotFound) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if exp.Status == store.ExportReady {
		return exp.S3Key, nil
	}
	return "", nil
}

func (s *Service) DeleteBout(ctx context.Context, sess Session, boutID string) error {
	statsbookKey, err := s.purgeBout(ctx, boutID, func(b store.Bout) bool { return b.OwnerID == sess.UserID })
	if errors.Is(err, store.ErrNotFound) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if statsbookKey != "" && s.objects != nil {
		if err := s.objects.DeleteStatsbookExport(ctx, statsbookKey); err != nil {
			slog.WarnContext(ctx, "delete statsbook export failed after bout delete", "bout_id", boutID, "key", statsbookKey, "error", err)
		}
	}
	return nil
}

// boutDeleteBatch keeps each drain transaction well under DSQL's 3,000-row per-transaction cap.
const boutDeleteBatch = 500

// visibleBout hides a bout that a delete has fenced, so every caller answers as if it were already gone.
func visibleBout(b store.Bout, err error) (store.Bout, error) {
	if err == nil && isDeleting(b) {
		return store.Bout{}, store.ErrNotFound
	}
	return b, err
}

func isDeleting(b store.Bout) bool { return b.Status == store.BoutDeleting }

// purgeBout deletes a bout in several transactions so its event log and idempotency keys never exceed the DSQL row cap.
// It first fences the bout as deleting and stales every station lease so no command can add rows mid-drain; a bout
// left deleting by an interrupted run is picked up again by the next call. It returns store.ErrNotFound when the
// bout is gone or allow rejects it, and otherwise the ready StatsBook object key the caller should remove.
func (s *Service) purgeBout(ctx context.Context, boutID string, allow func(store.Bout) bool) (string, error) {
	err := s.repo.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		b, err := tx.LockBoutStatus(ctx, boutID)
		if err != nil {
			return err
		}
		if !allow(b) {
			return store.ErrNotFound
		}
		if err := tx.BumpAllRoleLeases(ctx, boutID); err != nil {
			return err
		}
		return tx.MarkBoutDeleting(ctx, boutID)
	})
	if err != nil {
		return "", err
	}
	if err := s.drainBoutRows(ctx, boutID, store.Tx.DeleteBoutEventsBatch); err != nil {
		return "", err
	}
	if err := s.drainBoutRows(ctx, boutID, store.Tx.DeleteBoutIdempotencyBatch); err != nil {
		return "", err
	}
	var key string
	err = s.repo.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		if _, err := tx.LockBoutStatus(ctx, boutID); err != nil {
			return err
		}
		var err error
		key, err = readyStatsbookKey(ctx, tx, boutID)
		if err != nil {
			return err
		}
		return tx.DeleteBout(ctx, boutID)
	})
	return key, err
}

func (s *Service) drainBoutRows(ctx context.Context, boutID string, del func(store.Tx, context.Context, string, int) (int64, error)) error {
	for {
		var n int64
		err := s.repo.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
			var err error
			n, err = del(tx, ctx, boutID, boutDeleteBatch)
			return err
		})
		if err != nil || n < boutDeleteBatch {
			return err
		}
	}
}

func (s *Service) BoutCoHNSOs(ctx context.Context, sess Session, boutID string) ([]CoHNSOView, error) {
	var out []CoHNSOView
	err := s.repo.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		if _, err := ownedBout(ctx, tx, sess, boutID, false); err != nil {
			return err
		}
		rows, err := tx.BoutCoHNSOs(ctx, boutID)
		if err != nil {
			return err
		}
		out = make([]CoHNSOView, 0, len(rows))
		for _, r := range rows {
			out = append(out, CoHNSOView{
				UserID: r.UserID, Username: r.Email, CreatedAt: r.CreatedAt.UTC().Format(time.RFC3339),
			})
		}
		return nil
	})
	return out, err
}

func (s *Service) AddBoutCoHNSO(ctx context.Context, sess Session, boutID, username string) (CoHNSOView, error) {
	username, ok := normalizeUsername(username)
	if !ok {
		return CoHNSOView{}, ErrInvalidInput
	}
	var out CoHNSOView
	err := s.repo.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		b, err := ownedBout(ctx, tx, sess, boutID, false)
		if err != nil {
			return err
		}
		u, err := tx.UserByEmail(ctx, username)
		if errors.Is(err, store.ErrNotFound) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if u.ID == b.OwnerID {
			return ErrInvalidInput
		}
		rec := store.BoutCoHNSO{
			BoutID: boutID, UserID: u.ID, Email: u.Email, AddedBy: sess.UserID, CreatedAt: s.now(),
		}
		if err := tx.UpsertBoutCoHNSO(ctx, rec); err != nil {
			return err
		}
		out = CoHNSOView{UserID: rec.UserID, Username: rec.Email, CreatedAt: rec.CreatedAt.UTC().Format(time.RFC3339)}
		return nil
	})
	return out, err
}

func (s *Service) RemoveBoutCoHNSO(ctx context.Context, sess Session, boutID, userID string) error {
	if userID == "" {
		return ErrInvalidInput
	}
	return s.repo.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		b, err := ownedBout(ctx, tx, sess, boutID, false)
		if err != nil {
			return err
		}
		if b.OwnerID != sess.UserID && userID != sess.UserID {
			return ErrNotFound
		}
		return tx.DeleteBoutCoHNSO(ctx, boutID, userID)
	})
}

func (s *Service) SetBoutSponsors(ctx context.Context, sess Session, boutID string, sponsorIDs []string) error {
	if len(sponsorIDs) > 50 {
		return ErrInvalidInput
	}
	return s.repo.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		if _, err := ownedBout(ctx, tx, sess, boutID, false); err != nil {
			return err
		}
		for _, id := range sponsorIDs {
			if _, err := tx.Sponsor(ctx, sess.UserID, id); err != nil {
				return ErrNotFound
			}
		}
		return tx.ReplaceBoutSponsors(ctx, boutID, sess.UserID, uniqueIDs(sponsorIDs))
	})
}

var sponsorTiers = []string{"presenting", "intermission", "banner", "ticker"}

// Raster only: an uploaded SVG served from the site origin could run script, so the type allowlist excludes it.
var sponsorTypes = map[string]string{"image/webp": "webp", "image/png": "png", "image/jpeg": "jpg"}

const maxSponsorBytes = 2 << 20

type SponsorInput struct {
	SponsorID string `json:"sponsor_id,omitempty"`
	Name      string `json:"name"`
	Tier      string `json:"tier"`
	AssetKey  string `json:"asset_key"`
	ClickURL  string `json:"click_url,omitempty"`
	DisplayMs int    `json:"display_ms,omitempty"`
	Active    *bool  `json:"active,omitempty"`
}

type SponsorView struct {
	SponsorID string `json:"sponsor_id"`
	Name      string `json:"name"`
	Tier      string `json:"tier"`
	AssetKey  string `json:"asset_key"`
	AssetURL  string `json:"asset_url"`
	ClickURL  string `json:"click_url,omitempty"`
	DisplayMs int    `json:"display_ms"`
	Active    bool   `json:"active"`
}

func sponsorView(sp store.Sponsor) SponsorView {
	return SponsorView{
		SponsorID: sp.SponsorID, Name: sp.Name, Tier: sp.Tier, AssetKey: sp.AssetKey, AssetURL: "/" + sp.AssetKey,
		ClickURL: sp.ClickURL, DisplayMs: sp.DisplayMs, Active: sp.Active,
	}
}

var sponsorAssetName = regexp.MustCompile(`^[a-f0-9]{8,64}\.(webp|png|jpg)$`)

// validAssetKey accepts exactly sponsors/{owner_id}/{hex}.{ext}, which is also the only shape upload-url ever signs.
func validAssetKey(ownerID, key string) bool {
	rest, ok := strings.CutPrefix(key, "sponsors/"+ownerID+"/")
	return ok && sponsorAssetName.MatchString(rest)
}

func validClickURL(raw string) bool {
	if raw == "" {
		return true
	}
	u, err := url.Parse(raw)
	return err == nil && len(raw) <= 2048 && (u.Scheme == "https" || u.Scheme == "http") && u.Host != "" && u.User == nil
}

func (s *Service) SponsorUploadURL(ctx context.Context, sess Session, contentType string, size int64) (PresignedPost, error) {
	ext, ok := sponsorTypes[contentType]
	if !ok || size <= 0 || size > maxSponsorBytes {
		return PresignedPost{}, ErrInvalidInput
	}
	if s.objects == nil {
		return PresignedPost{}, ErrUnavailable
	}
	if !s.sponsorUploadLimiter.allow(sess.UserID, s.now()) {
		return PresignedPost{}, ErrTooManySponsorUploads
	}
	key := "sponsors/" + sess.UserID + "/" + randomHex(16) + "." + ext
	return s.objects.PresignSponsorUpload(ctx, key, contentType, size)
}

func replacedSponsorAssetKey(ctx context.Context, tx store.Tx, userID, sponsorID, newAssetKey string) (oldKey string, exists bool, err error) {
	if sponsorID == "" {
		return "", false, nil
	}
	prev, err := tx.Sponsor(ctx, userID, sponsorID)
	if errors.Is(err, store.ErrNotFound) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	if prev.AssetKey != "" && prev.AssetKey != newAssetKey {
		return prev.AssetKey, true, nil
	}
	return "", true, nil
}

func (s *Service) UpsertSponsor(ctx context.Context, sess Session, in SponsorInput) (SponsorView, error) {
	name, ok := cleanText(in.Name, 80)
	if !ok || name == "" || !slices.Contains(sponsorTiers, in.Tier) || !validAssetKey(sess.UserID, in.AssetKey) || !validClickURL(in.ClickURL) ||
		in.DisplayMs < 0 || in.DisplayMs > 120_000 || in.SponsorID != "" && !boutKey.MatchString(in.SponsorID) {
		return SponsorView{}, ErrInvalidInput
	}
	sp := store.Sponsor{
		OwnerID: sess.UserID, SponsorID: in.SponsorID, Name: name, Tier: in.Tier, AssetKey: in.AssetKey, ClickURL: in.ClickURL,
		DisplayMs: in.DisplayMs, Active: in.Active == nil || *in.Active,
	}
	if sp.SponsorID == "" {
		sp.SponsorID = "sp_" + randomHex(8)
	}
	if sp.DisplayMs == 0 {
		sp.DisplayMs = 10_000
	}
	var oldAssetKey string
	err := s.repo.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		var exists bool
		var err error
		oldAssetKey, exists, err = replacedSponsorAssetKey(ctx, tx, sess.UserID, in.SponsorID, sp.AssetKey)
		if err != nil {
			return err
		}
		if !exists {
			sps, err := tx.SponsorsByOwner(ctx, sess.UserID)
			if err != nil {
				return err
			}
			if len(sps) >= maxSponsorsPerOwner {
				return ErrTooManySponsors
			}
		}
		return tx.UpsertSponsor(ctx, sp)
	})
	if err == nil && oldAssetKey != "" && s.objects != nil {
		if delErr := s.objects.DeleteSponsorAsset(ctx, oldAssetKey); delErr != nil {
			slog.WarnContext(ctx, "delete replaced sponsor asset failed", "sponsor_id", sp.SponsorID, "key", oldAssetKey, "error", delErr)
		}
	}
	return sponsorView(sp), err
}

func (s *Service) DeleteSponsor(ctx context.Context, sess Session, sponsorID string) error {
	var assetKey string
	err := s.repo.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		assetKey = ""
		sp, err := tx.Sponsor(ctx, sess.UserID, sponsorID)
		if errors.Is(err, store.ErrNotFound) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		assetKey = sp.AssetKey
		return tx.DeleteSponsor(ctx, sess.UserID, sponsorID)
	})
	if err != nil {
		return err
	}
	if assetKey != "" && s.objects != nil {
		if err := s.objects.DeleteSponsorAsset(ctx, assetKey); err != nil {
			slog.WarnContext(ctx, "delete sponsor asset failed after sponsor delete", "sponsor_id", sponsorID, "key", assetKey, "error", err)
		}
	}
	return nil
}

func (s *Service) Sponsors(ctx context.Context, sess Session) ([]SponsorView, error) {
	var out []SponsorView
	err := s.repo.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		out = []SponsorView{}
		sps, err := tx.SponsorsByOwner(ctx, sess.UserID)
		for _, sp := range sps {
			out = append(out, sponsorView(sp))
		}
		return err
	})
	return out, err
}
