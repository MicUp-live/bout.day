package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"regexp"
	"time"

	"jamline/internal/engine"
	"jamline/internal/pubsub"
	"jamline/internal/store"
)

var (
	ErrBoutNotFound    = errors.New("bout does not exist")
	ErrBoutFinal       = errors.New("bout is final; role tokens and requests are closed")
	ErrBoutNotOver     = errors.New("bout cannot be finalized before regulation and any overtime have ended")
	ErrInvalidConfig   = errors.New("service requires a repository and a broadcaster")
	ErrInvalidBoutSpec = errors.New("bout requires an id and short code of letters, digits, '-' or '_', a league id, and a join pin of 6 to 64 characters")
)

const (
	defaultMaxClockSkew = 15 * time.Second
	idempotencyTTL      = 24 * time.Hour
)

type Config struct {
	Repo        store.Repository
	Broadcaster pubsub.Broadcaster
	TokenKey    []byte
	// PreviousTokenKeys still verify tokens minted before a key rotation; only TokenKey signs.
	PreviousTokenKeys [][]byte
	// MaxClockSkew bounds how far a command's at_ms may sit from server time; zero means 15 seconds.
	MaxClockSkew time.Duration
	Now          func() time.Time
}

type Service struct {
	repo    store.Repository
	pub     pubsub.Broadcaster
	tokens  tokenSigner
	maxSkew time.Duration
	now     func() time.Time
}

func New(cfg Config) (*Service, error) {
	if cfg.Repo == nil || cfg.Broadcaster == nil || cfg.MaxClockSkew < 0 {
		return nil, ErrInvalidConfig
	}
	tokens, err := newTokenSigner(cfg.TokenKey, cfg.PreviousTokenKeys...)
	if err != nil {
		return nil, err
	}
	now := cfg.Now
	if now == nil {
		now = time.Now
	}
	skew := cfg.MaxClockSkew
	if skew == 0 {
		skew = defaultMaxClockSkew
	}
	return &Service{repo: cfg.Repo, pub: cfg.Broadcaster, tokens: tokens, maxSkew: skew, now: now}, nil
}

type BoutSpec struct {
	ID              string
	ShortCode       string
	LeagueID        string
	SanctioningBody string
	RulesetID       string
	Ruleset         engine.Ruleset
	// JoinPIN travels in the bout QR; a device must present it to ask for a role.
	JoinPIN string
}

// Bout ids and short codes become AppSync channel segments and URL paths, so they are limited to one safe path segment.
var boutKey = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

func (s *Service) CreateBout(ctx context.Context, spec BoutSpec) error {
	if !boutKey.MatchString(spec.ID) || !boutKey.MatchString(spec.ShortCode) || spec.LeagueID == "" || len(spec.LeagueID) > 128 ||
		len(spec.JoinPIN) < 6 || len(spec.JoinPIN) > 64 {
		return ErrInvalidBoutSpec
	}
	if _, err := engine.NewGame(spec.Ruleset); err != nil {
		return err
	}
	rules, err := json.Marshal(spec.Ruleset)
	if err != nil {
		return err
	}
	rulesetID := spec.RulesetID
	if rulesetID == "" {
		rulesetID = "standard-flat-track"
	}
	return s.repo.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		return tx.InsertBout(ctx, store.Bout{
			ID: spec.ID, ShortCode: spec.ShortCode, LeagueID: spec.LeagueID, SanctioningBody: spec.SanctioningBody,
			RulesetID: rulesetID, RulesetJSON: string(rules), Status: store.BoutScheduled, JoinPINHash: joinPINHash(spec.ID, spec.JoinPIN),
		})
	})
}

func joinPINHash(boutID, pin string) string {
	sum := sha256.Sum256([]byte(boutID + "\x00" + pin))
	return hex.EncodeToString(sum[:])
}

type BoutFinalDelta struct {
	Type   string `json:"type"`
	BoutID string `json:"bout_id"`
	Seq    int64  `json:"seq"`
	Score  Score  `json:"score"`
}

// FinalizeBout is the Head NSO sign-off: it closes the bout to every further command, role request, and approval.
func (s *Service) FinalizeBout(ctx context.Context, boutID string) (BoutFinalDelta, error) {
	var delta BoutFinalDelta
	err := s.repo.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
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
		r, err := replayBout(ctx, tx, bout, nil)
		if err != nil {
			return err
		}
		st := r.game.State()
		if st.Phase != engine.PhaseRegulationEnded {
			return ErrBoutNotOver
		}
		score := r.game.Score()
		delta = BoutFinalDelta{Type: "bout_final", BoutID: boutID, Seq: r.lastSeq, Score: Score{Home: score.Home, Away: score.Away}}
		return tx.UpdateBoutSummary(ctx, boutID, store.BoutSummary{
			Status: store.BoutFinal, CurrentPeriod: st.Period, CurrentJam: st.Jam, InOvertime: st.InOvertime, InSuddenScore: st.InSuddenScoring,
		})
	})
	if err != nil {
		return BoutFinalDelta{}, err
	}
	s.publish(ctx, boutChannel(boutID, "public"), delta)
	return delta, nil
}

// PruneIdempotencyKeys deletes up to limit expired command keys; a scheduled worker calls it until it returns fewer than limit.
func (s *Service) PruneIdempotencyKeys(ctx context.Context, limit int) (int64, error) {
	var n int64
	err := s.repo.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		var err error
		n, err = tx.DeleteExpiredIdempotency(ctx, s.now(), limit)
		return err
	})
	return n, err
}

// The commit already happened, so a failed fan-out is logged rather than surfaced; subscribers recover the gap through catch-up reads.
func (s *Service) publish(ctx context.Context, channel string, delta any) {
	if err := s.pub.Publish(ctx, channel, delta); err != nil {
		slog.WarnContext(ctx, "publish failed after commit", "channel", channel, "error", err)
	}
}

func boutChannel(boutID, audience string) string {
	return "/bouts/" + boutID + "/" + audience
}
