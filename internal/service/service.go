package service

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"log/slog"
	"strings"
	"time"

	"jamline/internal/pubsub"
	"jamline/internal/store"
)

var (
	ErrInvalidConfig = errors.New("service requires a repository, a broadcaster, and a token key")
	ErrBoutNotFound  = errors.New("bout does not exist")
	ErrBoutFinal     = errors.New("bout is final; role tokens and requests are closed")
	ErrBoutNotOver   = errors.New("bout cannot be finalized before regulation and any overtime have ended")
	ErrNotFound      = errors.New("resource does not exist or is owned by another account")
	ErrInvalidInput  = errors.New("request fields are missing or invalid")
	ErrUnavailable   = errors.New("this deployment has no backing service for the request")
)

const (
	defaultMaxPastDrift   = 45 * time.Second
	defaultMaxFutureDrift = 2 * time.Second
	idempotencyTTL        = 24 * time.Hour
)

// RealtimeInfo is the live-updates endpoint handed to clients in public-snapshot: either AppSync Events in AWS or a
// same-origin SSE stream in offline cmd/local mode. nil means realtime is off and clients poll.
type RealtimeInfo struct {
	HTTPDomain     string `json:"http_domain,omitempty"`
	RealtimeDomain string `json:"realtime_domain,omitempty"`
	APIKey         string `json:"api_key,omitempty"`
	SSEURL         string `json:"sse_url,omitempty"`
}

// PresignedPost is an S3 browser upload: POST the fields plus the file as multipart form data to URL.
type PresignedPost struct {
	URL      string            `json:"url"`
	Fields   map[string]string `json:"fields"`
	AssetKey string            `json:"asset_key"`
}

type ObjectStore interface {
	PresignSponsorUpload(ctx context.Context, key, contentType string, maxBytes int64) (PresignedPost, error)
	DeleteSponsorAsset(ctx context.Context, key string) error
	PresignStatsbookDownload(ctx context.Context, key string) (string, error)
	DeleteStatsbookExport(ctx context.Context, key string) error
	PutStatsbookTemplate(ctx context.Context, key string, body []byte) error
	DeleteStatsbookTemplate(ctx context.Context, key string) error
}

type StatsbookQueue interface {
	EnqueueStatsbook(ctx context.Context, job StatsbookJob) error
}

type Config struct {
	Repo        store.Repository
	Broadcaster pubsub.Broadcaster
	TokenKey    []byte
	// PreviousTokenKeys still verify tokens and sessions minted before a key rotation; only TokenKey signs.
	PreviousTokenKeys [][]byte
	// MaxPastDrift and MaxFutureDrift bound client_occurred_at_server_ms; zero means 45 s and 2 s.
	MaxPastDrift              time.Duration
	MaxFutureDrift            time.Duration
	Now                       func() time.Time
	Realtime                  func(ctx context.Context) (*RealtimeInfo, error)
	Objects                   ObjectStore
	Statsbooks                StatsbookQueue
	StatsbookTemplateFallback bool
	// DisableRegistration closes POST /api/auth/register once the deployment's Head NSO accounts exist.
	DisableRegistration bool
}

type Service struct {
	repo                      store.Repository
	pub                       pubsub.Broadcaster
	tokens                    tokenSigner
	sessionKeys               [][]byte
	maxPast                   time.Duration
	maxFuture                 time.Duration
	now                       func() time.Time
	realtime                  func(ctx context.Context) (*RealtimeInfo, error)
	objects                   ObjectStore
	statsbooks                StatsbookQueue
	statsbookTemplateFallback bool
	noRegister                bool
	pinLimiter                pinTracker
	recoverLimiter            pinTracker
	sponsorUploadLimiter      pinTracker
}

func New(cfg Config) (*Service, error) {
	if cfg.Repo == nil || cfg.Broadcaster == nil || cfg.MaxPastDrift < 0 || cfg.MaxFutureDrift < 0 {
		return nil, ErrInvalidConfig
	}
	tokens, err := newTokenSigner(cfg.TokenKey, cfg.PreviousTokenKeys...)
	if err != nil {
		return nil, err
	}
	s := &Service{
		repo: cfg.Repo, pub: cfg.Broadcaster, tokens: tokens, maxPast: cfg.MaxPastDrift, maxFuture: cfg.MaxFutureDrift, now: cfg.Now,
		realtime: cfg.Realtime, objects: cfg.Objects, statsbooks: cfg.Statsbooks, noRegister: cfg.DisableRegistration,
		statsbookTemplateFallback: cfg.StatsbookTemplateFallback,
		sponsorUploadLimiter:      pinTracker{limit: maxSponsorUploadsPerWindow, window: sponsorUploadWindow},
	}
	// Session cookies get their own derived key so a role JWT can never be replayed as a cookie or the reverse.
	for _, k := range append([][]byte{cfg.TokenKey}, cfg.PreviousTokenKeys...) {
		m := hmac.New(sha256.New, k)
		m.Write([]byte("jamline-session-v1"))
		s.sessionKeys = append(s.sessionKeys, m.Sum(nil))
	}
	if s.now == nil {
		s.now = time.Now
	}
	if s.maxPast == 0 {
		s.maxPast = defaultMaxPastDrift
	}
	if s.maxFuture == 0 {
		s.maxFuture = defaultMaxFutureDrift
	}
	return s, nil
}

// The commit already happened, so a failed fan-out is logged rather than surfaced; subscribers recover the gap through catch-up reads.
func (s *Service) publish(ctx context.Context, channel string, delta any) {
	if err := s.pub.Publish(ctx, channel, delta); err != nil {
		slog.WarnContext(ctx, "publish failed after commit", "channel", channel, "error", err)
	}
}

// Channels are /{namespace}/{bout_id} across the public, nso, and hnso AppSync namespaces.
// AppSync Events channel segments allow [A-Za-z0-9-] only (no underscores), so b_... maps to b-... on the wire.
func ChannelSegment(boutID string) string { return strings.ReplaceAll(boutID, "_", "-") }
func PublicChannel(boutID string) string  { return "/public/" + ChannelSegment(boutID) }
func NSOChannel(boutID string) string     { return "/nso/" + ChannelSegment(boutID) }
func HNSOChannel(boutID string) string    { return "/hnso/" + ChannelSegment(boutID) }

func randomHex(n int) string {
	buf := make([]byte, n)
	_, _ = rand.Read(buf)
	return hex.EncodeToString(buf)
}

// newUUIDv7 keeps event ids time-ordered within a millisecond bucket so (created_at_ms, event_id) lists events in arrival order.
func newUUIDv7(nowMs int64) string {
	var b [16]byte
	_, _ = rand.Read(b[6:])
	var ts [8]byte
	binary.BigEndian.PutUint64(ts[:], uint64(nowMs))
	copy(b[:6], ts[2:])
	b[6] = 0x70 | b[6]&0x0f
	b[8] = 0x80 | b[8]&0x3f
	h := hex.EncodeToString(b[:])
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// PruneIdempotencyKeys deletes up to limit expired command keys; the StatsBook worker calls it after each export until it returns fewer than limit.
func (s *Service) PruneIdempotencyKeys(ctx context.Context, limit int) (int64, error) {
	var n int64
	err := s.repo.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		var err error
		n, err = tx.DeleteExpiredIdempotency(ctx, s.now().Add(-idempotencyTTL), limit)
		return err
	})
	return n, err
}
