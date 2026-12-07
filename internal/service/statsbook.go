package service

import (
	"context"
	"errors"
	"log/slog"

	"jamline/internal/engine"
	"jamline/internal/store"
)

var ErrBoutNotFinal = errors.New("StatsBook export needs a finalized bout")

type StatsbookOfficial struct {
	Role string
	Name string
}

// StatsbookData is everything the exporter writes, taken from the replayed engine plus the bout header and role locks.
type StatsbookData struct {
	Bout      store.Bout
	Rules     engine.Ruleset
	Teams     BoutTeams
	Officials []StatsbookOfficial
	Game      *engine.Game
	Score     Score
}

func (s *Service) StatsbookData(ctx context.Context, boutID string) (StatsbookData, error) {
	var d StatsbookData
	err := s.repo.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		bout, err := tx.Bout(ctx, boutID)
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
		rules, err := loadRules(bout)
		if err != nil {
			return err
		}
		teams, err := boutTeams(ctx, tx, bout, r.game)
		if err != nil {
			return err
		}
		locks, err := tx.RoleLocks(ctx, boutID)
		if err != nil {
			return err
		}
		seen := map[string]bool{}
		for _, l := range locks {
			if l.Status == store.RolePending || isCoachRole(l.Role) || seen[l.Role+"\x00"+l.OfficialName] {
				continue
			}
			seen[l.Role+"\x00"+l.OfficialName] = true
			d.Officials = append(d.Officials, StatsbookOfficial{Role: l.Role, Name: l.OfficialName})
		}
		score := r.game.Score()
		d.Bout, d.Rules, d.Teams, d.Game, d.Score = bout, rules, teams, r.game, Score{Home: score.Home, Away: score.Away}
		return nil
	})
	return d, err
}

type StatsbookStatus struct {
	Status string `json:"status"`
	URL    string `json:"url,omitempty"`
}

func (s *Service) RequestStatsbook(ctx context.Context, sess Session, boutID string) (StatsbookStatus, error) {
	if s.statsbooks == nil {
		return StatsbookStatus{}, ErrUnavailable
	}
	err := s.repo.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		bout, err := ownedBout(ctx, tx, sess, boutID, false)
		if err != nil {
			return err
		}
		if bout.Status != store.BoutFinal {
			return ErrBoutNotFinal
		}
		return tx.UpsertStatsbookExport(ctx, store.StatsbookExport{BoutID: boutID, Status: store.ExportQueued})
	})
	if err != nil {
		return StatsbookStatus{}, err
	}
	if err := s.statsbooks.EnqueueStatsbook(ctx, boutID); err != nil {
		return StatsbookStatus{}, err
	}
	return StatsbookStatus{Status: store.ExportQueued}, nil
}

func (s *Service) enqueueStatsbook(ctx context.Context, boutID string) {
	if err := s.statsbooks.EnqueueStatsbook(ctx, boutID); err != nil {
		slog.WarnContext(ctx, "statsbook enqueue failed after finalize; POST /statsbook retries it", "bout_id", boutID, "error", err)
	}
}

func (s *Service) Statsbook(ctx context.Context, sess Session, boutID string) (StatsbookStatus, error) {
	var exp store.StatsbookExport
	err := s.repo.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		if _, err := ownedBout(ctx, tx, sess, boutID, false); err != nil {
			return err
		}
		var err error
		exp, err = tx.StatsbookExport(ctx, boutID)
		if errors.Is(err, store.ErrNotFound) {
			return ErrNotFound
		}
		return err
	})
	if err != nil {
		return StatsbookStatus{}, err
	}
	st := StatsbookStatus{Status: exp.Status}
	if exp.Status == store.ExportReady && exp.S3Key != "" {
		if s.objects == nil {
			return StatsbookStatus{}, ErrUnavailable
		}
		if st.URL, err = s.objects.PresignStatsbookDownload(ctx, exp.S3Key); err != nil {
			return StatsbookStatus{}, err
		}
	}
	return st, nil
}

// MarkStatsbook is the worker's write-back once the .xlsx is stored (or failed).
func (s *Service) MarkStatsbook(ctx context.Context, boutID, status, key string) error {
	return s.repo.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		return tx.UpsertStatsbookExport(ctx, store.StatsbookExport{BoutID: boutID, Status: status, S3Key: key})
	})
}
