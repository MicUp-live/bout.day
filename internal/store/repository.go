package store

import (
	"context"
	"errors"
)

var ErrNotFound = errors.New("row not found")

const (
	BoutScheduled = "scheduled"
	BoutLive      = "live"
	BoutFinal     = "final"

	RolePending = "pending"
	RoleLocked  = "locked"
	RoleRevoked = "revoked"
)

type Bout struct {
	ID              string
	ShortCode       string
	TournamentID    string
	LeagueID        string
	SanctioningBody string
	RulesetID       string
	RulesetJSON     string
	Status          string
}

type BoutSummary struct {
	Status        string
	CurrentPeriod int
	CurrentJam    int
	InJam         bool
	InOvertime    bool
	InSuddenScore bool
}

type RoleLock struct {
	BoutID       string
	Role         string
	DeviceID     string
	OfficialName string
	Status       string
	LeaseEpoch   int64
}

type Event struct {
	BoutID      string
	Seq         int64
	ActorName   string
	ActorRole   string
	EventType   string
	PayloadJSON string
}

type IdempotencyRecord struct {
	Key          string
	RequestHash  string
	Seq          int64
	ResponseJSON string
}

type Clock struct {
	Type              string
	Running           bool
	BaseMs            int64
	StartedAtServerMs int64
	MaxMs             int64
	CountDown         bool
}

type ScoringTrip struct {
	TripNo  int
	Points  int
	AfterSP bool
}

type BoxTrip struct {
	ID                string
	TeamID            string
	SkaterID          string
	IsCurrent         bool
	ClockRunning      bool
	BaseMs            int64
	StartedAtServerMs int64
}

type Sponsor struct {
	SponsorID string
	Name      string
	Tier      string
	AssetKey  string
	ClickURL  string
	DisplayMs int
}

// Repository runs fn in one transaction and re-runs it from the start when the commit loses an optimistic-concurrency race, so fn must be free of side effects outside tx.
type Repository interface {
	WithTx(ctx context.Context, fn func(ctx context.Context, tx Tx) error) error
}

type Tx interface {
	InsertBout(ctx context.Context, bout Bout) error
	GetBout(ctx context.Context, boutID string) (Bout, error)
	GetBoutByShortCode(ctx context.Context, shortCode string) (Bout, error)
	LockBout(ctx context.Context, boutID string) (Bout, error)
	UpdateBoutSummary(ctx context.Context, boutID string, summary BoutSummary) error

	RoleLockForUpdate(ctx context.Context, boutID, role, deviceID string) (RoleLock, error)
	RoleLocksForUpdate(ctx context.Context, boutID, role string) ([]RoleLock, error)
	UpsertRoleLock(ctx context.Context, lock RoleLock) error

	Events(ctx context.Context, boutID string) ([]Event, error)
	InsertEvent(ctx context.Context, event Event) error

	Idempotency(ctx context.Context, boutID, key string) (IdempotencyRecord, bool, error)
	InsertIdempotency(ctx context.Context, boutID string, record IdempotencyRecord) error

	UpsertClocks(ctx context.Context, boutID string, clocks []Clock) error
	ReplaceScoringTrips(ctx context.Context, boutID string, period, jam int, teamID string, trips []ScoringTrip) error
	UpsertBoxTrip(ctx context.Context, boutID string, trip BoxTrip) error

	ActiveSponsors(ctx context.Context, leagueID, boutID, tournamentID string) ([]Sponsor, error)
}
