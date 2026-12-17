package service

import (
	"context"
	"encoding/json"
	"errors"

	"jamline/internal/engine"
	"jamline/internal/store"
)

// catchUpOverlapMs re-reads events committed up to 5 s before after_ts: created_at_ms comes from each writer's clock
// inside its own (possibly retried) transaction, so a commit can land slightly behind one the client already saw;
// clients dedupe on event_id.
const (
	catchUpOverlapMs = 5000
	catchUpLimit     = 500
)

type TeamInfo struct {
	TeamID   string         `json:"team_id"`
	Name     string         `json:"name"`
	ColorHex string         `json:"color_hex"`
	Roster   []RosterSkater `json:"roster"`
}

type BoutTeams struct {
	Home TeamInfo `json:"home"`
	Away TeamInfo `json:"away"`
}

type SponsorSlot struct {
	SponsorID string `json:"sponsor_id"`
	Name      string `json:"name"`
	Tier      string `json:"tier"`
	AssetURL  string `json:"asset_url"`
	ClickURL  string `json:"click_url,omitempty"`
	DisplayMs int    `json:"display_ms"`
}

type PublicSnapshot struct {
	BoutID          string        `json:"bout_id"`
	ShortCode       string        `json:"short_code"`
	Title           string        `json:"title"`
	Venue           string        `json:"venue"`
	EventDate       string        `json:"event_date,omitempty"`
	SanctioningBody string        `json:"sanctioning_body"`
	Status          string        `json:"status"`
	LastEventTs     int64         `json:"last_event_ts"`
	ServerNowMs     int64         `json:"server_now_ms"`
	Teams           BoutTeams     `json:"teams"`
	State           Snapshot      `json:"state"`
	Sponsors        []SponsorSlot `json:"sponsors"`
	Realtime        *RealtimeInfo `json:"realtime"`
}

func teamInfo(ctx context.Context, tx store.Tx, teamID string, game *engine.Game, side engine.TeamSide) (TeamInfo, error) {
	t, err := tx.Team(ctx, teamID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return TeamInfo{}, err
	}
	info := TeamInfo{TeamID: teamID, Name: t.Name, ColorHex: t.ColorHex, Roster: []RosterSkater{}}
	for _, sk := range game.TeamRoster(side) {
		info.Roster = append(info.Roster, RosterSkater{ID: sk.ID, Number: sk.Number, Name: sk.Name, Captain: sk.Captain, Alternate: sk.Alternate})
	}
	return info, nil
}

func boutTeams(ctx context.Context, tx store.Tx, bout store.Bout, game *engine.Game) (BoutTeams, error) {
	home, err := teamInfo(ctx, tx, bout.HomeTeamID, game, engine.Home)
	if err != nil {
		return BoutTeams{}, err
	}
	away, err := teamInfo(ctx, tx, bout.AwayTeamID, game, engine.Away)
	return BoutTeams{Home: home, Away: away}, err
}

// PublicSnapshot is the spectator hydrate behind the 2 s CloudFront cache; it never carries NSO-internal fields.
func (s *Service) PublicSnapshot(ctx context.Context, shortCode string) (PublicSnapshot, error) {
	var snap PublicSnapshot
	err := s.repo.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		bout, err := visibleBout(tx.BoutByShortCode(ctx, shortCode))
		if errors.Is(err, store.ErrNotFound) {
			return ErrBoutNotFound
		}
		if err != nil {
			return err
		}
		r, err := loadBout(ctx, tx, bout)
		if err != nil {
			return err
		}
		teams, err := boutTeams(ctx, tx, bout, r.game)
		if err != nil {
			return err
		}
		sponsors, err := tx.BoutSponsors(ctx, bout.ID)
		if err != nil {
			return err
		}
		nowMs := s.now().UnixMilli()
		snap = PublicSnapshot{
			BoutID: bout.ID, ShortCode: bout.ShortCode, Title: bout.Title, Venue: bout.Venue, EventDate: bout.EventDate,
			SanctioningBody: bout.SanctioningBody, Status: bout.Status, LastEventTs: r.lastTs, ServerNowMs: nowMs, Teams: teams,
			State: snapshot(r.game, max(nowMs, r.game.LastCommandMs())), Sponsors: make([]SponsorSlot, 0, len(sponsors)),
		}
		for _, sp := range sponsors {
			if !validAssetKey(sp.OwnerID, sp.AssetKey) {
				continue
			}
			slot := SponsorSlot{SponsorID: sp.SponsorID, Name: sp.Name, Tier: sp.Tier, AssetURL: "/" + sp.AssetKey, DisplayMs: sp.DisplayMs}
			if validClickURL(sp.ClickURL) {
				slot.ClickURL = sp.ClickURL
			}
			snap.Sponsors = append(snap.Sponsors, slot)
		}
		return nil
	})
	if err != nil {
		return PublicSnapshot{}, err
	}
	if s.realtime != nil {
		if snap.Realtime, err = s.realtime(ctx); err != nil {
			return PublicSnapshot{}, err
		}
	}
	return snap, nil
}

// authorizeNSO checks a scoped token against the bout and, for stations, the current lease; the hnso token may also read finalized bouts for stats review.
func (s *Service) authorizeNSO(ctx context.Context, tx store.Tx, token, boutID string) (Claims, store.Bout, error) {
	claims, err := s.tokens.verify(token, s.now(), s.maxFuture)
	if err != nil || claims.BoutID != boutID {
		return Claims{}, store.Bout{}, ErrInvalidToken
	}
	bout, err := visibleBout(tx.Bout(ctx, boutID))
	if errors.Is(err, store.ErrNotFound) {
		return Claims{}, store.Bout{}, ErrBoutNotFound
	}
	if err != nil {
		return Claims{}, store.Bout{}, err
	}
	if claims.Role == RoleHNSO {
		if err := checkHNSOMembership(ctx, tx, claims, bout); err != nil {
			return Claims{}, store.Bout{}, err
		}
		return claims, bout, nil
	}
	if isCoachRole(claims.Role) {
		return Claims{}, store.Bout{}, ErrRoleNotPermitted
	}
	leases, err := tx.RoleLeases(ctx, boutID)
	if err != nil {
		return Claims{}, store.Bout{}, err
	}
	for _, l := range leases {
		if l.Role == claims.Role && l.ActiveDeviceID == claims.DeviceID && l.LeaseEpoch == claims.LeaseEpoch {
			return claims, bout, nil
		}
	}
	if bout.Status == store.BoutFinal {
		return Claims{}, store.Bout{}, ErrBoutFinal
	}
	return Claims{}, store.Bout{}, ErrStaleLease
}

type PenaltyView struct {
	PenaltyID string `json:"penalty_id"`
	Team      string `json:"team"`
	SkaterID  string `json:"skater_id"`
	Code      string `json:"code"`
	Period    int    `json:"period"`
	Jam       int    `json:"jam"`
	BoxTripID string `json:"box_trip_id,omitempty"`
}

type JamLineupView struct {
	Period int    `json:"period"`
	Jam    int    `json:"jam"`
	Team   string `json:"team"`
	Lineup Lineup `json:"lineup"`
}

type JamScoreView struct {
	Period           int          `json:"period"`
	Jam              int          `json:"jam"`
	ImmediateScoring bool         `json:"immediate_scoring,omitempty"`
	Home             JamTeamState `json:"home"`
	Away             JamTeamState `json:"away"`
}

type NSOSnapshot struct {
	PublicSnapshot
	ExpiredBox   map[string][]ExpiredTrip `json:"expired_box,omitempty"`
	Role         string                   `json:"role"`
	DeviceID     string                   `json:"device_id"`
	OfficialName string                   `json:"official_name"`
	LeaseEpoch   int64                    `json:"lease_epoch"`
	Stations     []StationView            `json:"stations"`
	Penalties    []PenaltyView            `json:"penalties"`
	Lineups      []JamLineupView          `json:"lineups"`
	JamScores    []JamScoreView           `json:"jam_scores,omitempty"`
}

type ExpiredTrip struct {
	BoxTripID string `json:"box_trip_id"`
	SkaterID  string `json:"skater_id"`
}

// NSOSnapshot is the uncached authoritative hydrate on NSO reload or reconnect; it is ad-free, so sponsors are omitted.
func (s *Service) NSOSnapshot(ctx context.Context, token, boutID string) (NSOSnapshot, error) {
	var snap NSOSnapshot
	err := s.repo.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		claims, bout, err := s.authorizeNSO(ctx, tx, token, boutID)
		if err != nil {
			return err
		}
		r, err := loadBout(ctx, tx, bout)
		if err != nil {
			return err
		}
		teams, err := boutTeams(ctx, tx, bout, r.game)
		if err != nil {
			return err
		}
		leases, err := tx.RoleLeases(ctx, boutID)
		if err != nil {
			return err
		}
		locks, err := tx.RoleLocks(ctx, boutID)
		if err != nil {
			return err
		}
		nowMs := s.now().UnixMilli()
		penalties, lineups := collectNSOPenaltiesAndLineups(r.game)
		snap = NSOSnapshot{
			PublicSnapshot: PublicSnapshot{
				BoutID: bout.ID, ShortCode: bout.ShortCode, Title: bout.Title, Venue: bout.Venue, EventDate: bout.EventDate,
				SanctioningBody: bout.SanctioningBody, Status: bout.Status, LastEventTs: r.lastTs, ServerNowMs: nowMs, Teams: teams,
				State: snapshot(r.game, max(nowMs, r.game.LastCommandMs())), Sponsors: []SponsorSlot{},
			},
			Role: claims.Role, DeviceID: claims.DeviceID, OfficialName: claims.OfficialName, LeaseEpoch: claims.LeaseEpoch,
			Stations: buildStationViews(leases, locks, claims.DeviceID), Penalties: penalties, Lineups: lineups,
		}
		switch claims.Role {
		case RoleSK, RoleSK1, RoleSK2, RoleHNSO:
			snap.JamScores = collectNSOJamScores(r.game)
		}
		// Keep unbounded history off the 5 KB live scoreboard channel.
		if claims.Role == RolePBT || claims.Role == RoleHNSO {
			snap.ExpiredBox = make(map[string][]ExpiredTrip)
			for _, trip := range r.game.BoxTrips(max(nowMs, r.game.LastCommandMs())) {
				if trip.EndedAtExpiry {
					team := teamID(trip.Team)
					id := trip.SkaterID
					if trip.SubstitutedBy != "" {
						id = trip.SubstitutedBy
					}
					snap.ExpiredBox[team] = append(snap.ExpiredBox[team], ExpiredTrip{BoxTripID: itoa(int(trip.ID)), SkaterID: id})
				}
			}
		}
		return nil
	})
	if err != nil {
		return NSOSnapshot{}, err
	}
	if s.realtime != nil {
		if snap.Realtime, err = s.realtime(ctx); err != nil {
			return NSOSnapshot{}, err
		}
	}
	return snap, nil
}

func buildStationViews(leases []store.RoleLease, locks []store.RoleLock, callerDeviceID string) []StationView {
	stations := make([]StationView, 0, len(leases))
	for _, l := range leases {
		st := StationView{Role: l.Role, LeaseEpoch: l.LeaseEpoch}
		for _, lk := range locks {
			if lk.Role == l.Role && lk.Status == store.RoleLocked && lk.DeviceID == l.ActiveDeviceID && lk.LeaseEpoch == l.LeaseEpoch {
				st.OfficialName = lk.OfficialName
			}
		}
		if l.ActiveDeviceID == callerDeviceID {
			st.DeviceID = l.ActiveDeviceID
		}
		stations = append(stations, st)
	}
	return stations
}

func collectNSOJamScores(game *engine.Game) []JamScoreView {
	ids := game.JamIDs()
	out := make([]JamScoreView, 0, len(ids))
	for _, id := range ids {
		home, okH := game.TeamJamScore(id, engine.Home)
		away, okA := game.TeamJamScore(id, engine.Away)
		if !okH && !okA {
			continue
		}
		out = append(out, JamScoreView{
			Period:           id.Period,
			Jam:              id.Number,
			ImmediateScoring: home.ImmediateScoring || away.ImmediateScoring,
			Home:             jamTeamState(home),
			Away:             jamTeamState(away),
		})
	}
	return out
}

func collectNSOPenaltiesAndLineups(game *engine.Game) ([]PenaltyView, []JamLineupView) {
	penalties := []PenaltyView{}
	lineups := []JamLineupView{}
	// A lineup can be saved before the starting whistle adds its jam to JamIDs.
	jams := append(game.JamIDs(), game.NextJamID())
	for _, side := range []engine.TeamSide{engine.Home, engine.Away} {
		for _, p := range game.SkaterPenalties(side) {
			pv := PenaltyView{PenaltyID: itoa(int(p.ID)), Team: teamID(side), SkaterID: p.SkaterID, Code: p.Code, Period: p.Jam.Period, Jam: p.Jam.Number}
			if p.BoxTripID != 0 {
				pv.BoxTripID = itoa(int(p.BoxTripID))
			}
			penalties = append(penalties, pv)
		}
		for _, jam := range jams {
			if jammer, pivot, blockers, ok := game.JamLineup(jam, side); ok {
				lineups = append(lineups, JamLineupView{
					Period: jam.Period, Jam: jam.Number, Team: teamID(side), Lineup: Lineup{Jammer: jammer, Pivot: pivot, Blockers: blockers},
				})
			}
		}
	}
	return penalties, lineups
}

type EventView struct {
	EventID     string          `json:"event_id"`
	CreatedAtMs int64           `json:"created_at_ms"`
	Type        string          `json:"type"`
	ActorRole   string          `json:"actor_role"`
	ActorName   string          `json:"actor_name"`
	Command     json.RawMessage `json:"command"`
}

type EventPage struct {
	BoutID      string      `json:"bout_id"`
	Events      []EventView `json:"events"`
	LastEventTs int64       `json:"last_event_ts"`
	// Truncated means more than one page is missing; the client hydrates from nso-snapshot instead of paging.
	Truncated   bool     `json:"truncated"`
	ServerNowMs int64    `json:"server_now_ms"`
	State       Snapshot `json:"state"`
}

// EventsAfter is the NSO catch-up read: events with created_at_ms >= after_ts - 5000 plus the authoritative state.
func (s *Service) EventsAfter(ctx context.Context, token, boutID string, afterTs int64) (EventPage, error) {
	var page EventPage
	err := s.repo.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		_, bout, err := s.authorizeNSO(ctx, tx, token, boutID)
		if err != nil {
			return err
		}
		events, err := tx.EventsSince(ctx, boutID, afterTs-catchUpOverlapMs, catchUpLimit+1)
		if err != nil {
			return err
		}
		page = EventPage{BoutID: boutID, Events: []EventView{}, Truncated: len(events) > catchUpLimit}
		for _, e := range events[:min(len(events), catchUpLimit)] {
			// Only the HNSO audit may expose account identifiers and decision context.
			var cmd Command
			if err := json.Unmarshal([]byte(e.PayloadJSON), &cmd); err != nil {
				return err
			}
			payload, err := json.Marshal(cmd)
			if err != nil {
				return err
			}
			page.Events = append(page.Events, EventView{
				EventID: e.EventID, CreatedAtMs: e.CreatedAtMs, Type: e.EventType, ActorRole: e.ActorRole, ActorName: e.ActorName,
				Command: payload,
			})
		}
		r, err := loadBout(ctx, tx, bout)
		if err != nil {
			return err
		}
		nowMs := s.now().UnixMilli()
		page.LastEventTs, page.ServerNowMs, page.State = r.lastTs, nowMs, snapshot(r.game, max(nowMs, r.game.LastCommandMs()))
		return nil
	})
	return page, err
}

func (s *Service) authorizeCoach(ctx context.Context, tx store.Tx, token, boutID string) (Claims, store.Bout, engine.TeamSide, string, error) {
	claims, err := s.tokens.verify(token, s.now(), s.maxFuture)
	if err != nil || claims.BoutID != boutID {
		return Claims{}, store.Bout{}, 0, "", ErrInvalidToken
	}
	side, sideStr, ok := coachSide(claims.Role)
	if !ok {
		return Claims{}, store.Bout{}, 0, "", ErrRoleNotPermitted
	}
	bout, err := visibleBout(tx.Bout(ctx, boutID))
	if errors.Is(err, store.ErrNotFound) {
		return Claims{}, store.Bout{}, 0, "", ErrBoutNotFound
	}
	if err != nil {
		return Claims{}, store.Bout{}, 0, "", err
	}
	if bout.Status == store.BoutFinal {
		return Claims{}, store.Bout{}, 0, "", ErrBoutFinal
	}
	locks, err := tx.RoleLocks(ctx, boutID)
	if err != nil {
		return Claims{}, store.Bout{}, 0, "", err
	}
	for _, l := range locks {
		if l.Role == claims.Role && l.DeviceID == claims.DeviceID && l.RequestID == claims.RequestID && l.Status == store.RoleLocked {
			return claims, bout, side, sideStr, nil
		}
	}
	return Claims{}, store.Bout{}, 0, "", ErrStaleLease
}

type CoachTeamMeta struct {
	TeamID   string `json:"team_id"`
	Name     string `json:"name"`
	ColorHex string `json:"color_hex"`
}

type CoachTeamsMeta struct {
	Home CoachTeamMeta `json:"home"`
	Away CoachTeamMeta `json:"away"`
}

type CoachSkater struct {
	ID            string `json:"id"`
	Number        string `json:"number"`
	Name          string `json:"name,omitempty"`
	Captain       bool   `json:"captain,omitempty"`
	Alternate     bool   `json:"alternate,omitempty"`
	FouledOut     bool   `json:"fouled_out,omitempty"`
	Expelled      bool   `json:"expelled,omitempty"`
	SafetyRemoved bool   `json:"safety_removed,omitempty"`
	InjurySitOut  int    `json:"injury_sit_out,omitempty"`
	Ineligible    bool   `json:"ineligible,omitempty"`
}

type JamRef struct {
	Period int `json:"period"`
	Jam    int `json:"jam"`
}

type CoachPlanInput struct {
	JammerID   string   `json:"jammer_id"`
	PivotID    string   `json:"pivot_id"`
	BlockerIDs []string `json:"blocker_ids"`
}

type CoachPlanView struct {
	TargetPeriod int      `json:"target_period"`
	TargetJam    int      `json:"target_jam"`
	JammerID     string   `json:"jammer_id"`
	PivotID      string   `json:"pivot_id"`
	BlockerIDs   []string `json:"blocker_ids"`
	UpdatedAtMs  int64    `json:"updated_at_ms"`
}

type CoachSnapshot struct {
	BoutID          string          `json:"bout_id"`
	ShortCode       string          `json:"short_code"`
	Title           string          `json:"title"`
	Venue           string          `json:"venue"`
	EventDate       string          `json:"event_date,omitempty"`
	SanctioningBody string          `json:"sanctioning_body"`
	Status          string          `json:"status"`
	LastEventTs     int64           `json:"last_event_ts"`
	ServerNowMs     int64           `json:"server_now_ms"`
	Role            string          `json:"role"`
	Side            string          `json:"side"`
	DeviceID        string          `json:"device_id"`
	OfficialName    string          `json:"official_name"`
	Teams           CoachTeamsMeta  `json:"teams"`
	State           Snapshot        `json:"state"`
	Roster          []CoachSkater   `json:"roster"`
	Jams            []JamRef        `json:"jams"`
	Lineups         []JamLineupView `json:"lineups"`
	Penalties       []PenaltyView   `json:"penalties"`
	Box             []BoxState      `json:"box"`
	NextPeriod      int             `json:"next_period"`
	NextJam         int             `json:"next_jam"`
	NextJamPlan     *CoachPlanView  `json:"next_jam_plan"`
	Realtime        *RealtimeInfo   `json:"realtime"`
}

func coachTeamMeta(ctx context.Context, tx store.Tx, teamID string) (CoachTeamMeta, error) {
	t, err := tx.Team(ctx, teamID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return CoachTeamMeta{}, err
	}
	return CoachTeamMeta{TeamID: teamID, Name: t.Name, ColorHex: t.ColorHex}, nil
}

// CoachSnapshot returns an ad-free, own-team-scoped read model for an approved bench coach device.
func (s *Service) CoachSnapshot(ctx context.Context, token, boutID string) (CoachSnapshot, error) {
	var snap CoachSnapshot
	err := s.repo.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		var err error
		snap, err = s.coachSnapshotTx(ctx, tx, token, boutID)
		return err
	})
	if err != nil {
		return CoachSnapshot{}, err
	}
	if s.realtime != nil {
		if snap.Realtime, err = s.realtime(ctx); err != nil {
			return CoachSnapshot{}, err
		}
	}
	return snap, nil
}

func (s *Service) coachSnapshotTx(ctx context.Context, tx store.Tx, token, boutID string) (CoachSnapshot, error) {
	claims, bout, side, sideStr, err := s.authorizeCoach(ctx, tx, token, boutID)
	if err != nil {
		return CoachSnapshot{}, err
	}
	r, err := loadBout(ctx, tx, bout)
	if err != nil {
		return CoachSnapshot{}, err
	}
	homeMeta, err := coachTeamMeta(ctx, tx, bout.HomeTeamID)
	if err != nil {
		return CoachSnapshot{}, err
	}
	awayMeta, err := coachTeamMeta(ctx, tx, bout.AwayTeamID)
	if err != nil {
		return CoachSnapshot{}, err
	}
	nowMs := s.now().UnixMilli()
	st, ownBox := scrubOpponentState(side, snapshot(r.game, max(nowMs, r.game.LastCommandMs())))
	next := r.game.NextJamID()
	roster, penalties, jams, lineups := collectCoachTeamData(r.game, side, sideStr)
	nextPlan, err := loadNextJamPlan(ctx, tx, boutID, sideStr, next)
	if err != nil {
		return CoachSnapshot{}, err
	}
	return CoachSnapshot{
		BoutID: bout.ID, ShortCode: bout.ShortCode, Title: bout.Title, Venue: bout.Venue, EventDate: bout.EventDate,
		SanctioningBody: bout.SanctioningBody, Status: bout.Status, LastEventTs: r.lastTs, ServerNowMs: nowMs,
		Role: claims.Role, Side: sideStr, DeviceID: claims.DeviceID, OfficialName: claims.OfficialName,
		Teams: CoachTeamsMeta{Home: homeMeta, Away: awayMeta}, State: st,
		Roster: roster, Jams: jams, Lineups: lineups, Penalties: penalties, Box: ownBox,
		NextPeriod: next.Period, NextJam: next.Number, NextJamPlan: nextPlan,
	}, nil
}

// scrubOpponentState hides opponent-private skater/box/penalty details while keeping scoreboard totals and timeouts.
func scrubOpponentState(side engine.TeamSide, st Snapshot) (Snapshot, []BoxState) {
	scrub := func(ts *TeamState) {
		ts.Box = []BoxState{}
		ts.PenaltyCounts = map[string]int{}
		ts.Ineligible = []string{}
		ts.ForfeitWarning = false
	}
	if side == engine.Home {
		ownBox := st.Teams.Home.Box
		scrub(&st.Teams.Away)
		return st, ownBox
	}
	ownBox := st.Teams.Away.Box
	scrub(&st.Teams.Home)
	return st, ownBox
}

func collectCoachTeamData(game *engine.Game, side engine.TeamSide, sideStr string) ([]CoachSkater, []PenaltyView, []JamRef, []JamLineupView) {
	curPeriod := game.State().Period
	roster := []CoachSkater{}
	for _, sk := range game.TeamRoster(side) {
		roster = append(roster, CoachSkater{
			ID: sk.ID, Number: sk.Number, Name: sk.Name, Captain: sk.Captain, Alternate: sk.Alternate,
			FouledOut: sk.FouledOut, Expelled: sk.Expelled, SafetyRemoved: sk.SafetyRemoved,
			InjurySitOut: sk.InjurySitOut, Ineligible: !sk.Eligible(curPeriod),
		})
	}
	penalties := []PenaltyView{}
	for _, p := range game.SkaterPenalties(side) {
		pv := PenaltyView{PenaltyID: itoa(int(p.ID)), Team: sideStr, SkaterID: p.SkaterID, Code: p.Code, Period: p.Jam.Period, Jam: p.Jam.Number}
		if p.BoxTripID != 0 {
			pv.BoxTripID = itoa(int(p.BoxTripID))
		}
		penalties = append(penalties, pv)
	}
	jams := []JamRef{}
	lineups := []JamLineupView{}
	for _, jam := range game.JamIDs() {
		jams = append(jams, JamRef{Period: jam.Period, Jam: jam.Number})
		if jammer, pivot, blockers, ok := game.JamLineup(jam, side); ok {
			lineups = append(lineups, JamLineupView{
				Period: jam.Period, Jam: jam.Number, Team: sideStr, Lineup: Lineup{Jammer: jammer, Pivot: pivot, Blockers: blockers},
			})
		}
	}
	return roster, penalties, jams, lineups
}

func loadNextJamPlan(ctx context.Context, tx store.Tx, boutID, sideStr string, next engine.JamID) (*CoachPlanView, error) {
	plan, err := tx.CoachPlan(ctx, boutID, sideStr)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if plan.TargetPeriod != next.Period || plan.TargetJam != next.Number {
		return nil, nil
	}
	var blockers []string
	if err := json.Unmarshal([]byte(plan.BlockersJSON), &blockers); err != nil || blockers == nil {
		blockers = []string{}
	}
	return &CoachPlanView{
		TargetPeriod: plan.TargetPeriod, TargetJam: plan.TargetJam,
		JammerID: plan.JammerID, PivotID: plan.PivotID, BlockerIDs: blockers,
		UpdatedAtMs: plan.UpdatedAt.UnixMilli(),
	}, nil
}

// SaveCoachPlan validates and persists the team's upcoming-jam lineup plan without publishing to any public channel.
func (s *Service) SaveCoachPlan(ctx context.Context, token, boutID string, in CoachPlanInput) (CoachPlanView, error) {
	if len(in.BlockerIDs) > 3 {
		return CoachPlanView{}, ErrInvalidInput
	}
	var view CoachPlanView
	err := s.repo.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		_, bout, side, sideStr, err := s.authorizeCoach(ctx, tx, token, boutID)
		if err != nil {
			return err
		}
		r, err := loadBout(ctx, tx, bout)
		if err != nil {
			return err
		}
		blockers, err := validateCoachPlanSkaters(r.game, side, in)
		if err != nil {
			return err
		}
		rawBlockers, err := json.Marshal(blockers)
		if err != nil {
			return err
		}
		next := r.game.NextJamID()
		now := s.now()
		if err := tx.UpsertCoachPlan(ctx, store.CoachPlan{
			BoutID: boutID, Side: sideStr, TargetPeriod: next.Period, TargetJam: next.Number,
			JammerID: in.JammerID, PivotID: in.PivotID, BlockersJSON: string(rawBlockers), UpdatedAt: now,
		}); err != nil {
			return err
		}
		view = CoachPlanView{
			TargetPeriod: next.Period, TargetJam: next.Number,
			JammerID: in.JammerID, PivotID: in.PivotID, BlockerIDs: blockers,
			UpdatedAtMs: now.UnixMilli(),
		}
		return nil
	})
	return view, err
}

func validateCoachPlanSkaters(game *engine.Game, side engine.TeamSide, in CoachPlanInput) ([]string, error) {
	rosterIDs := make(map[string]struct{})
	for _, sk := range game.TeamRoster(side) {
		rosterIDs[sk.ID] = struct{}{}
	}
	seen := make(map[string]struct{}, 5)
	check := func(id string, allowEmpty bool) error {
		if id == "" {
			if allowEmpty {
				return nil
			}
			return ErrInvalidInput
		}
		if _, ok := rosterIDs[id]; !ok {
			return ErrInvalidInput
		}
		if _, dup := seen[id]; dup {
			return ErrInvalidInput
		}
		seen[id] = struct{}{}
		return nil
	}
	if err := check(in.JammerID, true); err != nil {
		return nil, err
	}
	if err := check(in.PivotID, true); err != nil {
		return nil, err
	}
	blockers := make([]string, 0, len(in.BlockerIDs))
	for _, id := range in.BlockerIDs {
		if err := check(id, false); err != nil {
			return nil, err
		}
		blockers = append(blockers, id)
	}
	return blockers, nil
}
