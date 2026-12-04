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
		bout, err := tx.BoutByShortCode(ctx, shortCode)
		if errors.Is(err, store.ErrNotFound) {
			return ErrBoutNotFound
		}
		if err != nil {
			return err
		}
		r, err := replayBout(ctx, tx, bout)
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

// authorizeNSO checks a scoped token against the bout and, for stations, the current lease; the hnso token needs a non-final bout.
func (s *Service) authorizeNSO(ctx context.Context, tx store.Tx, token, boutID string) (Claims, store.Bout, error) {
	claims, err := s.tokens.verify(token, s.now(), s.maxFuture)
	if err != nil || claims.BoutID != boutID {
		return Claims{}, store.Bout{}, ErrInvalidToken
	}
	bout, err := tx.Bout(ctx, boutID)
	if errors.Is(err, store.ErrNotFound) {
		return Claims{}, store.Bout{}, ErrBoutNotFound
	}
	if err != nil {
		return Claims{}, store.Bout{}, err
	}
	if claims.Role == RoleHNSO {
		if bout.Status == store.BoutFinal {
			return Claims{}, store.Bout{}, ErrBoutFinal
		}
		return claims, bout, nil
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

type NSOSnapshot struct {
	PublicSnapshot
	Role         string          `json:"role"`
	DeviceID     string          `json:"device_id"`
	OfficialName string          `json:"official_name"`
	LeaseEpoch   int64           `json:"lease_epoch"`
	Stations     []StationView   `json:"stations"`
	Penalties    []PenaltyView   `json:"penalties"`
	Lineups      []JamLineupView `json:"lineups"`
}

// NSOSnapshot is the uncached authoritative hydrate on NSO reload or reconnect; it is ad-free, so sponsors are omitted.
func (s *Service) NSOSnapshot(ctx context.Context, token, boutID string) (NSOSnapshot, error) {
	var snap NSOSnapshot
	err := s.repo.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		claims, bout, err := s.authorizeNSO(ctx, tx, token, boutID)
		if err != nil {
			return err
		}
		r, err := replayBout(ctx, tx, bout)
		if err != nil {
			return err
		}
		teams, err := boutTeams(ctx, tx, bout, r.game)
		if err != nil {
			return err
		}
		nowMs := s.now().UnixMilli()
		snap = NSOSnapshot{
			PublicSnapshot: PublicSnapshot{
				BoutID: bout.ID, ShortCode: bout.ShortCode, Title: bout.Title, Venue: bout.Venue, EventDate: bout.EventDate,
				SanctioningBody: bout.SanctioningBody, Status: bout.Status, LastEventTs: r.lastTs, ServerNowMs: nowMs, Teams: teams,
				State: snapshot(r.game, max(nowMs, r.game.LastCommandMs())), Sponsors: []SponsorSlot{},
			},
			Role: claims.Role, DeviceID: claims.DeviceID, OfficialName: claims.OfficialName, LeaseEpoch: claims.LeaseEpoch,
			Stations: []StationView{}, Penalties: []PenaltyView{}, Lineups: []JamLineupView{},
		}
		leases, err := tx.RoleLeases(ctx, boutID)
		if err != nil {
			return err
		}
		locks, err := tx.RoleLocks(ctx, boutID)
		if err != nil {
			return err
		}
		for _, l := range leases {
			st := StationView{Role: l.Role, LeaseEpoch: l.LeaseEpoch}
			for _, lk := range locks {
				if lk.Role == l.Role && lk.Status == store.RoleLocked && lk.DeviceID == l.ActiveDeviceID && lk.LeaseEpoch == l.LeaseEpoch {
					st.OfficialName = lk.OfficialName
				}
			}
			if l.ActiveDeviceID == claims.DeviceID {
				st.DeviceID = l.ActiveDeviceID
			}
			snap.Stations = append(snap.Stations, st)
		}
		for _, side := range []engine.TeamSide{engine.Home, engine.Away} {
			for _, p := range r.game.SkaterPenalties(side) {
				pv := PenaltyView{PenaltyID: itoa(int(p.ID)), Team: teamID(side), SkaterID: p.SkaterID, Code: p.Code, Period: p.Jam.Period, Jam: p.Jam.Number}
				if p.BoxTripID != 0 {
					pv.BoxTripID = itoa(int(p.BoxTripID))
				}
				snap.Penalties = append(snap.Penalties, pv)
			}
			for _, jam := range r.game.JamIDs() {
				if jammer, pivot, blockers, ok := r.game.JamLineup(jam, side); ok {
					snap.Lineups = append(snap.Lineups, JamLineupView{
						Period: jam.Period, Jam: jam.Number, Team: teamID(side), Lineup: Lineup{Jammer: jammer, Pivot: pivot, Blockers: blockers},
					})
				}
			}
		}
		return nil
	})
	return snap, err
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
			page.Events = append(page.Events, EventView{
				EventID: e.EventID, CreatedAtMs: e.CreatedAtMs, Type: e.EventType, ActorRole: e.ActorRole, ActorName: e.ActorName,
				Command: json.RawMessage(e.PayloadJSON),
			})
		}
		r, err := replayBout(ctx, tx, bout)
		if err != nil {
			return err
		}
		nowMs := s.now().UnixMilli()
		page.LastEventTs, page.ServerNowMs, page.State = r.lastTs, nowMs, snapshot(r.game, max(nowMs, r.game.LastCommandMs()))
		return nil
	})
	return page, err
}
