package service

import (
	"context"
	"errors"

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
		game, events, err := replayBout(ctx, tx, bout, nil)
		if err != nil {
			return err
		}
		sponsors, err := tx.ActiveSponsors(ctx, bout.LeagueID, bout.ID, bout.TournamentID)
		if err != nil {
			return err
		}
		snap = PublicSnapshot{
			BoutID: bout.ID, ShortCode: bout.ShortCode, SanctioningBody: bout.SanctioningBody, Status: bout.Status,
			State: snapshot(game), Sponsors: make([]SponsorSlot, 0, len(sponsors)),
		}
		if len(events) > 0 {
			snap.Seq = events[len(events)-1].Seq
		}
		for _, sp := range sponsors {
			snap.Sponsors = append(snap.Sponsors, SponsorSlot{
				SponsorID: sp.SponsorID, Name: sp.Name, Tier: sp.Tier, AssetURL: "/" + sp.AssetKey, ClickURL: sp.ClickURL, DisplayMs: sp.DisplayMs,
			})
		}
		return nil
	})
	snap.ServerNowMs = s.now().UnixMilli()
	return snap, err
}

type EventPage struct {
	BoutID    string          `json:"bout_id"`
	LatestSeq int64           `json:"latest_seq"`
	Events    []CommandResult `json:"events"`
}

// EventsAfter rebuilds the exact public deltas published after afterSeq, capped at catchUpLimit; latest_seq tells the client whether it must fall back to a snapshot.
func (s *Service) EventsAfter(ctx context.Context, boutID string, afterSeq int64) (EventPage, error) {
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
		_, events, err := replayBout(ctx, tx, bout, func(e store.Event, cmd Command, boxTrip engine.BoxTripID, game *engine.Game) {
			if e.Seq > afterSeq && len(page.Events) < catchUpLimit {
				page.Events = append(page.Events, commandResult(boutID, e.Seq, e.ActorRole, cmd, boxTrip, game))
			}
		})
		if err != nil {
			return err
		}
		if len(events) > 0 {
			page.LatestSeq = events[len(events)-1].Seq
		}
		return nil
	})
	return page, err
}
