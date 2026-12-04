package store

import (
	"context"
	"errors"
	"time"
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
	LeagueID        string
	SanctioningBody string
	RulesetID       string
	RulesetJSON     string
	Status          string
	JoinPINHash     string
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
	ActorRole    string
	Key          string
	RequestHash  string
	Seq          int64
	ResponseJSON string
	ExpiresAt    time.Time
}

// Snapshot is an engine checkpoint taken right after event Seq applied, so replay resumes from it instead of seq 1.
type Snapshot struct {
	Seq        int64
	ClocksJSON string
	EngineJSON string
}

type Clock struct {
	Type              string
	Running           bool
	BaseMs            int64
	StartedAtServerMs int64
	MaxMs             int64
	CountDown         bool
}

type JamKey struct {
	Period int
	Jam    int
	TeamID string
}

type JamScore struct {
	Lead             bool
	Lost             bool
	Calloff          bool
	Injury           bool
	NoInitial        bool
	StarPassTrip     int
	FirstTrip        int
	ImmediateScoring bool
}

type ScoringTrip struct {
	TripNo         int
	BeforeStarPass int
	AfterStarPass  int
	AfterSP        bool
}

type BoxTrip struct {
	ID                 string
	TeamID             string
	SkaterID           string
	Role               string
	IsCurrent          bool
	ClockRunning       bool
	BaseMs             int64
	StartedAtServerMs  int64
	Penalties          int
	PenaltyCodesJSON   string
	DurationMs         int64
	ShortenedToMs      int64
	TimingStopped      bool
	InQueue            bool
	Standing           bool
	RemovedFromPlay    bool
	StandingBesideBox  bool
	SubstitutedBy      string
	StartedInPeriod    int
	StartedInJam       int
	StartedBetweenJams bool
	EndedInPeriod      int
	EndedInJam         int
	EndedBetweenJams   bool
}

type Skater struct {
	TeamID         string
	SkaterID       string
	Number         string
	Name           string
	Captain        bool
	Alternate      bool
	FouledOut      bool
	Expelled       bool
	SafetyRemoved  bool
	InjurySitOut   int
	PeriodInjuries int
	RemovedPeriod  int
}

type Penalty struct {
	TeamID        string
	PenaltyID     int
	SkaterID      string
	Code          string
	Period        int
	Jam           int
	Role          string
	CaptainServed bool
	BoxTripID     string
}

type Fielding struct {
	Position string
	SkaterID string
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

	RoleLock(ctx context.Context, boutID, role, deviceID string) (RoleLock, error)
	RoleLocks(ctx context.Context, boutID string) ([]RoleLock, error)
	RoleLockForUpdate(ctx context.Context, boutID, role, deviceID string) (RoleLock, error)
	RoleLocksForUpdate(ctx context.Context, boutID, role string) ([]RoleLock, error)
	UpsertRoleLock(ctx context.Context, lock RoleLock) error

	// Events returns the bout's events with fromSeq <= seq <= toSeq in seq order.
	Events(ctx context.Context, boutID string, fromSeq, toSeq int64) ([]Event, error)
	LatestSeq(ctx context.Context, boutID string) (int64, error)
	InsertEvent(ctx context.Context, event Event) error

	// LatestSnapshot returns the newest checkpoint whose Seq is at most maxSeq.
	LatestSnapshot(ctx context.Context, boutID string, maxSeq int64) (Snapshot, bool, error)
	InsertSnapshot(ctx context.Context, boutID string, snapshot Snapshot) error

	Idempotency(ctx context.Context, boutID, actorRole, key string) (IdempotencyRecord, bool, error)
	UpsertIdempotency(ctx context.Context, boutID string, record IdempotencyRecord) error
	DeleteExpiredIdempotency(ctx context.Context, before time.Time, limit int) (int64, error)

	UpsertClocks(ctx context.Context, boutID string, clocks []Clock) error
	UpsertJamScore(ctx context.Context, boutID string, key JamKey, score JamScore) error
	DeleteJamScore(ctx context.Context, boutID string, key JamKey) error
	ReplaceScoringTrips(ctx context.Context, boutID string, key JamKey, trips []ScoringTrip) error
	ReplaceFieldings(ctx context.Context, boutID string, key JamKey, fieldings []Fielding) error
	UpsertBoxTrip(ctx context.Context, boutID string, trip BoxTrip) error
	DeleteBoxTrip(ctx context.Context, boutID, boxTripID string) error
	UpsertSkater(ctx context.Context, boutID string, skater Skater) error
	DeleteSkater(ctx context.Context, boutID, teamID, skaterID string) error
	UpsertPenalty(ctx context.Context, boutID string, penalty Penalty) error
	DeletePenalty(ctx context.Context, boutID, teamID string, penaltyID int) error

	ActiveSponsors(ctx context.Context, leagueID, boutID string) ([]Sponsor, error)
}
