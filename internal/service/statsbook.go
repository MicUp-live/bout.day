package service

import (
	"context"
	"crypto/rand"
	"errors"
	"log/slog"
	"time"

	"jamline/internal/engine"
	"jamline/internal/store"
)

var ErrBoutNotFinal = errors.New("StatsBook export needs a finalized bout")
var ErrStatsbookTemplateRequired = errors.New("upload a blank StatsBook template in Account & Security before exporting")
var ErrStatsbookSubmission = errors.New("could not queue the StatsBook export, try again")

const MaxStatsbookTemplateBytes = 1 << 20

type StatsbookJob struct {
	BoutID    string `json:"bout_id"`
	UserID    string `json:"user_id,omitempty"`
	RequestID string `json:"request_id,omitempty"`
}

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
		bout, err := visibleBout(tx.Bout(ctx, boutID))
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

// statsbookDownloadTTL stops handing out links half a day before the 7-day S3 lifecycle rule removes the export,
// so a presigned URL never points at an object that is about to vanish.
const statsbookDownloadTTL = 156 * time.Hour

const statsbookExpired = "expired"

func (s *Service) statsbookExpired(exp store.StatsbookExport) bool {
	return !exp.UpdatedAt.IsZero() && s.now().Sub(exp.UpdatedAt) >= statsbookDownloadTTL
}

type StatsbookStatus struct {
	Status string `json:"status"`
	URL    string `json:"url,omitempty"`
}

func (s *Service) RequestStatsbook(ctx context.Context, sess Session, boutID string) (StatsbookStatus, error) {
	if s.statsbooks == nil {
		return StatsbookStatus{}, ErrUnavailable
	}
	job := StatsbookJob{BoutID: boutID, UserID: sess.UserID, RequestID: rand.Text()}
	err := s.repo.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		bout, err := ownedBout(ctx, tx, sess, boutID, false)
		if err != nil {
			return err
		}
		if bout.Status != store.BoutFinal {
			return ErrBoutNotFinal
		}
		return s.queueStatsbook(ctx, tx, &job, bout.OwnerID)
	})
	if err != nil {
		return StatsbookStatus{}, err
	}
	if err := s.enqueueStatsbook(ctx, job); err != nil {
		return StatsbookStatus{}, err
	}
	return StatsbookStatus{Status: store.ExportQueued}, nil
}

func (s *Service) queueStatsbook(ctx context.Context, tx store.Tx, job *StatsbookJob, ownerID string) error {
	configured, err := tx.HasStatsbookTemplate(ctx, job.UserID)
	if err != nil {
		return err
	}
	// A Co-HNSO without their own template uses the bout owner's template when available.
	if !configured && ownerID != "" && ownerID != job.UserID {
		ownerConfigured, err := tx.HasStatsbookTemplate(ctx, ownerID)
		if err != nil {
			return err
		}
		if ownerConfigured {
			job.UserID = ownerID
			configured = true
		}
	}
	if !configured && !s.statsbookTemplateFallback {
		return ErrStatsbookTemplateRequired
	}
	// While queued, the key fences the worker against a newer request for the same bout.
	return tx.UpsertStatsbookExport(ctx, store.StatsbookExport{BoutID: job.BoutID, Status: store.ExportQueued, S3Key: job.RequestID})
}

func (s *Service) enqueueStatsbook(ctx context.Context, job StatsbookJob) error {
	err := s.statsbooks.EnqueueStatsbook(ctx, job)
	if err == nil {
		return nil
	}
	slog.WarnContext(ctx, "statsbook enqueue failed", "bout_id", job.BoutID, "export_request_id", job.RequestID, "error", err)
	// The request can time out after the queued row commits, so bound the repair separately.
	repairCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := s.FinishStatsbook(repairCtx, job, store.ExportFailed, ""); err != nil {
		slog.ErrorContext(repairCtx, "record statsbook submission failure", "bout_id", job.BoutID, "export_request_id", job.RequestID, "error", err)
	}
	return ErrStatsbookSubmission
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
			exp.Status = "none"
			return nil
		}
		return err
	})
	if err != nil {
		return StatsbookStatus{}, err
	}
	st := StatsbookStatus{Status: exp.Status}
	if exp.Status == store.ExportReady && exp.S3Key != "" && s.statsbookExpired(exp) {
		return StatsbookStatus{Status: statsbookExpired}, nil
	}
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

func (s *Service) FinishStatsbook(ctx context.Context, job StatsbookJob, status, key string) error {
	return s.repo.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		return tx.FinishStatsbookExport(ctx, store.StatsbookExport{BoutID: job.BoutID, Status: status, S3Key: key}, job.RequestID)
	})
}

func (s *Service) HasStatsbookTemplate(ctx context.Context, sess Session) (bool, error) {
	var configured bool
	err := s.repo.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		var err error
		configured, err = tx.HasStatsbookTemplate(ctx, sess.UserID)
		return err
	})
	return configured, err
}

func statsbookTemplateKey(userID string) string {
	return "templates/" + userID + "/statsbook.xlsx"
}

func (s *Service) SaveStatsbookTemplate(ctx context.Context, sess Session, workbook []byte) error {
	if s.objects == nil {
		return ErrUnavailable
	}
	if len(workbook) == 0 || len(workbook) > MaxStatsbookTemplateBytes {
		return ErrInvalidInput
	}
	key := statsbookTemplateKey(sess.UserID)
	if err := s.objects.PutStatsbookTemplate(ctx, key, workbook); err != nil {
		return err
	}
	return s.repo.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		return tx.SaveStatsbookTemplate(ctx, sess.UserID, key)
	})
}

func (s *Service) DeleteStatsbookTemplate(ctx context.Context, sess Session) error {
	var key string
	err := s.repo.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		var err error
		key, err = tx.StatsbookTemplateKey(ctx, sess.UserID)
		if errors.Is(err, store.ErrNotFound) {
			key = ""
			return nil
		}
		if err != nil {
			return err
		}
		return tx.DeleteStatsbookTemplate(ctx, sess.UserID)
	})
	if err != nil {
		return err
	}
	if key != "" && s.objects != nil {
		return s.objects.DeleteStatsbookTemplate(ctx, key)
	}
	return nil
}

func (s *Service) StatsbookTemplateKey(ctx context.Context, userID string) (string, error) {
	var key string
	err := s.repo.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		var err error
		key, err = tx.StatsbookTemplateKey(ctx, userID)
		return err
	})
	return key, err
}
