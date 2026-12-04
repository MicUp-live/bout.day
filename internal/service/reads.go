package service

import (
	"context"
	"errors"
	"net/url"
	"strings"

	"jamline/internal/engine"
	"jamline/internal/store"
)

// catchUpLimit matches the client's rule of falling back to a full snapshot once a gap exceeds 200 events.
const catchUpLimit = 200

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
	SanctioningBody string        `json:"sanctioning_body"`
	Status          string        `json:"status"`
	Seq             int64         `json:"seq"`
	ServerNowMs     int64         `json:"server_now_ms"`
	State           Snapshot      `json:"state"`
	Sponsors        []SponsorSlot `json:"sponsors"`
}

// sponsorAssetURL keeps every asset under the site's own /sponsors/ origin path; a key that could escape it
// (protocol-relative //host, a scheme, .., or a backslash) disqualifies the sponsor instead of being rewritten.
func sponsorAssetURL(key string) (string, bool) {
	if strings.HasPrefix(key, "//") {
		return "", false
	}
	key = strings.TrimPrefix(key, "/")
	if key == "" || strings.Contains(key, "..") || strings.Contains(key, "\\") || strings.Contains(key, ":") || strings.ContainsAny(key, "?#") {
		return "", false
	}
	return "/" + key, true
}

func sponsorClickURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil {
		return ""
	}
	return u.String()
}

// PublicSnapshot reads one consistent snapshot without locking the bout row, so spectator hydration never contends with NSO writes.
func (s *Service) PublicSnapshot(ctx context.Context, shortCode string) (PublicSnapshot, error) {
	var snap PublicSnapshot
	err := s.repo.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		bout, err := tx.GetBoutByShortCode(ctx, shortCode)
		if errors.Is(err, store.ErrNotFound) {
			return ErrBoutNotFound
		}
		if err != nil {
			return err
		}
		r, err := replayBout(ctx, tx, bout, nil)
		if err != nil {
			return err
		}
		sponsors, err := tx.ActiveSponsors(ctx, bout.LeagueID, bout.ID)
		if err != nil {
			return err
		}
		nowMs := s.now().UnixMilli()
		snap = PublicSnapshot{
			BoutID: bout.ID, ShortCode: bout.ShortCode, SanctioningBody: bout.SanctioningBody, Status: bout.Status, Seq: r.lastSeq,
			ServerNowMs: nowMs, State: snapshot(r.game, max(nowMs, r.game.LastCommandMs())), Sponsors: make([]SponsorSlot, 0, len(sponsors)),
		}
		for _, sp := range sponsors {
			asset, ok := sponsorAssetURL(sp.AssetKey)
			if !ok {
				continue
			}
			snap.Sponsors = append(snap.Sponsors, SponsorSlot{
				SponsorID: sp.SponsorID, Name: sp.Name, Tier: sp.Tier, AssetURL: asset, ClickURL: sponsorClickURL(sp.ClickURL), DisplayMs: sp.DisplayMs,
			})
		}
		return nil
	})
	return snap, err
}

// Viewer is the caller of an NSO-internal read: the Head NSO session checked by the HTTP layer, or an NSO role token.
type Viewer struct {
	HNSO  bool
	Token string
}

// authorizeViewer returns the token's claims for an NSO whose lease is still current; the Head NSO needs no lease.
func (s *Service) authorizeViewer(ctx context.Context, tx store.Tx, v Viewer, boutID string) (Claims, error) {
	if v.HNSO {
		return Claims{}, nil
	}
	claims, err := s.tokens.verify(v.Token, s.now(), s.maxSkew)
	if err != nil || claims.BoutID != boutID {
		return Claims{}, ErrInvalidToken
	}
	lock, err := tx.RoleLock(ctx, boutID, claims.Role, claims.DeviceID)
	if errors.Is(err, store.ErrNotFound) || err == nil && (lock.Status != store.RoleLocked || lock.LeaseEpoch != claims.LeaseEpoch) {
		return Claims{}, ErrStaleLease
	}
	return claims, err
}

type EventPage struct {
	BoutID    string          `json:"bout_id"`
	LatestSeq int64           `json:"latest_seq"`
	Events    []CommandResult `json:"events"`
}

// EventsAfter rebuilds the exact deltas committed after afterSeq, capped at catchUpLimit, resuming from the newest checkpoint
// at or before afterSeq; latest_seq tells the client whether it must fall back to a snapshot.
func (s *Service) EventsAfter(ctx context.Context, v Viewer, boutID string, afterSeq int64) (EventPage, error) {
	var page EventPage
	err := s.repo.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		page = EventPage{BoutID: boutID, Events: []CommandResult{}}
		bout, err := tx.GetBout(ctx, boutID)
		if errors.Is(err, store.ErrNotFound) {
			return ErrBoutNotFound
		}
		if err != nil {
			return err
		}
		if _, err := s.authorizeViewer(ctx, tx, v, boutID); err != nil {
			return err
		}
		if page.LatestSeq, err = tx.LatestSeq(ctx, boutID); err != nil {
			return err
		}
		_, err = replayRange(ctx, tx, bout, replayWindow{maxSnapshotSeq: afterSeq, toSeq: afterSeq + catchUpLimit,
			visit: func(e store.Event, cmd Command, ids createdIDs, game *engine.Game) {
				if e.Seq > afterSeq {
					page.Events = append(page.Events, commandResult(boutID, e.Seq, e.ActorRole, cmd, ids, game))
				}
			}})
		return err
	})
	return page, err
}

type RoleLockView struct {
	Role         string `json:"role"`
	DeviceID     string `json:"device_id,omitempty"`
	OfficialName string `json:"official_name"`
	Status       string `json:"status"`
	LeaseEpoch   int64  `json:"lease_epoch"`
}

// RoleLocks is the catch-up read for missed /hnso and /nso fan-out. The Head NSO sees every request; an NSO sees who holds
// each locked role but only its own device id.
func (s *Service) RoleLocks(ctx context.Context, v Viewer, boutID string) ([]RoleLockView, error) {
	var views []RoleLockView
	err := s.repo.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		views = []RoleLockView{}
		if _, err := tx.GetBout(ctx, boutID); errors.Is(err, store.ErrNotFound) {
			return ErrBoutNotFound
		} else if err != nil {
			return err
		}
		claims, err := s.authorizeViewer(ctx, tx, v, boutID)
		if err != nil {
			return err
		}
		locks, err := tx.RoleLocks(ctx, boutID)
		if err != nil {
			return err
		}
		for _, l := range locks {
			view := RoleLockView{Role: l.Role, DeviceID: l.DeviceID, OfficialName: l.OfficialName, Status: l.Status, LeaseEpoch: l.LeaseEpoch}
			if !v.HNSO {
				if l.Status != store.RoleLocked {
					continue
				}
				if l.DeviceID != claims.DeviceID {
					view.DeviceID = ""
				}
			}
			views = append(views, view)
		}
		return nil
	})
	return views, err
}
