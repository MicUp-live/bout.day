package service

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"time"

	"jamline/internal/engine"
	"jamline/internal/pubsub"
	"jamline/internal/store"
)

var (
	ErrBoutNotFound    = errors.New("bout does not exist")
	ErrBoutFinal       = errors.New("bout is final; role tokens and requests are closed")
	ErrInvalidConfig   = errors.New("service requires a repository, a broadcaster, and a token key of at least 32 bytes")
	ErrInvalidBoutSpec = errors.New("bout requires an id, short code, and league id")
)

type Config struct {
	Repo        store.Repository
	Broadcaster pubsub.Broadcaster
	TokenKey    []byte
	Now         func() time.Time
}

type Service struct {
	repo   store.Repository
	pub    pubsub.Broadcaster
	tokens tokenSigner
	now    func() time.Time
}

func New(cfg Config) (*Service, error) {
	if cfg.Repo == nil || cfg.Broadcaster == nil || len(cfg.TokenKey) < 32 {
		return nil, ErrInvalidConfig
	}
	now := cfg.Now
	if now == nil {
		now = time.Now
	}
	return &Service{repo: cfg.Repo, pub: cfg.Broadcaster, tokens: tokenSigner{key: cfg.TokenKey}, now: now}, nil
}

type BoutSpec struct {
	ID              string
	ShortCode       string
	TournamentID    string
	LeagueID        string
	SanctioningBody string
	RulesetID       string
	Ruleset         engine.Ruleset
}

func (s *Service) CreateBout(ctx context.Context, spec BoutSpec) error {
	if spec.ID == "" || spec.ShortCode == "" || spec.LeagueID == "" {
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
			ID: spec.ID, ShortCode: spec.ShortCode, TournamentID: spec.TournamentID, LeagueID: spec.LeagueID,
			SanctioningBody: spec.SanctioningBody, RulesetID: rulesetID, RulesetJSON: string(rules), Status: store.BoutScheduled,
		})
	})
}

// The commit already happened, so a failed fan-out is logged rather than surfaced; subscribers recover the gap through after_seq catch-up.
func (s *Service) publish(ctx context.Context, channel string, delta any) {
	if err := s.pub.Publish(ctx, channel, delta); err != nil {
		slog.WarnContext(ctx, "publish failed after commit", "channel", channel, "error", err)
	}
}

func boutChannel(boutID, audience string) string {
	return "/bouts/" + boutID + "/" + audience
}
