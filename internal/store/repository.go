package store

import (
	"context"
	"errors"
	"time"
)

var (
	ErrNotFound           = errors.New("row not found")
	ErrDuplicateShortCode = errors.New("short code already exists")
)

const (
	BoutScheduled = "scheduled"
	BoutLive      = "live"
	BoutFinal     = "final"
	// BoutDeleting fences a bout whose child rows are being drained in batches; every read and command treats it as gone.
	BoutDeleting = "deleting"

	RolePending = "pending"
	RoleLocked  = "locked"
	RoleRevoked = "revoked"

	ExportQueued = "queued"
	ExportReady  = "ready"
	ExportFailed = "failed"
)

type User struct {
	ID           string
	Email        string
	PasswordHash string
}

type UserPasskey struct {
	CredentialID   string
	UserID         string
	Name           string
	AAGUID         string
	CredentialJSON string
	SignCount      uint32
	CreatedAt      time.Time
	LastUsedAt     *time.Time
}

type WebAuthnChallenge struct {
	ChallengeID string
	Purpose     string
	UserID      string
	SessionJSON string
	ExpiresAt   time.Time
}

type Team struct {
	ID       string
	OwnerID  string
	Name     string
	ColorHex string
}

type Skater struct {
	ID     string
	TeamID string
	Number string
	Name   string
}

type Bout struct {
	ID              string
	ShortCode       string
	JoinPIN         string
	OwnerID         string
	HomeTeamID      string
	AwayTeamID      string
	Title           string
	Venue           string
	EventDate       string // YYYY-MM-DD or ""
	SanctioningBody string
	RulesetID       string
	RulesetJSON     string
	Status          string
	CreatedAt       time.Time
}

type BoutSummary struct {
	Status        string
	CurrentPeriod int
	CurrentJam    int
	InJam         bool
	InOvertime    bool
	InSuddenScore bool
}

type BoutTeam struct {
	TeamID       string
	Side         string
	TimeoutsLeft int
	ReviewsLeft  int
}

// RoleLease is the per-station fencing row: every command locks it FOR UPDATE, and every approval, revoke, or finalize
// bumps LeaseEpoch so tokens minted for an earlier epoch stop committing.
type RoleLease struct {
	Role           string
	ActiveDeviceID string
	LeaseEpoch     int64
}

type RoleLock struct {
	BoutID          string
	RequestID       string
	ClaimSecretHash string
	Role            string
	DeviceID        string
	OfficialName    string
	Status          string
	LeaseEpoch      int64
	UpdatedAt       time.Time
}

type Event struct {
	BoutID      string
	CreatedAtMs int64
	EventID     string
	ActorName   string
	ActorRole   string
	EventType   string
	PayloadJSON string
}

type IdempotencyRecord struct {
	Key          string
	RequestHash  string
	ResponseJSON string
	CreatedAt    time.Time
}

type Clock struct {
	Type              string
	Running           bool
	BaseMs            int64
	StartedAtServerMs int64
	MaxMs             int64
	CountDown         bool
}

// ClockSnapshot is one row of the bounded per-bout state ring: the clock anchors and jam pointer for audit, plus the
// engine state the next command hydrates from, so no command ever replays the event log.
type ClockSnapshot struct {
	Seq          int64
	ClocksJSON   string
	JamStateJSON string
	EngineJSON   string
	AtMs         int64
}

type JamKey struct {
	Period int
	Jam    int
}

type Jam struct {
	CallOff            bool
	InjuryContinuation bool
}

type JamTeam struct {
	Lead      bool
	LostLead  bool
	StarPass  bool
	CallOff   bool
	Injury    bool
	NoInitial bool
	JamPoints int
}

type ScoringTrip struct {
	TripNo  int
	Points  int
	AfterSP bool
}

type Fielding struct {
	Position   string
	SkaterID   string
	NotOnTrack bool
}

type Penalty struct {
	ID       string
	Period   int
	Jam      int
	TeamID   string
	SkaterID string
	Code     string
	Served   bool
	FoExp    bool
}

type Timeout struct {
	ID             string
	Period         int
	Jam            int
	OwnerType      string
	IsReview       bool
	ReviewRetained bool
}

type BoxTrip struct {
	ID                string
	Period            int
	StartJam          int
	EndJam            int // 0 while the trip is still open
	TeamID            string
	SkaterID          string
	IsCurrent         bool
	ClockRunning      bool
	BaseMs            int64
	StartedAtServerMs int64
	DetailJSON        string
}

type Sponsor struct {
	OwnerID   string
	SponsorID string
	Name      string
	Tier      string
	AssetKey  string
	ClickURL  string
	DisplayMs int
	Active    bool
}

type StatsbookExport struct {
	BoutID    string
	Status    string
	S3Key     string
	UpdatedAt time.Time
}

type CoachPlan struct {
	BoutID       string
	Side         string
	TargetPeriod int
	TargetJam    int
	JammerID     string
	PivotID      string
	BlockersJSON string
	UpdatedAt    time.Time
}

type UserKeybindings struct {
	UserID       string
	BindingsJSON string
	UpdatedAt    time.Time
}

type BoutCoHNSO struct {
	BoutID    string
	UserID    string
	Email     string
	AddedBy   string
	CreatedAt time.Time
}

// Repository runs fn in one transaction and re-runs it from the start when the commit loses an optimistic-concurrency race, so fn must be free of side effects outside tx.
type Repository interface {
	WithTx(ctx context.Context, fn func(ctx context.Context, tx Tx) error) error
}

type Tx interface {
	InsertUser(ctx context.Context, u User) error
	UserByEmail(ctx context.Context, email string) (User, error)
	UserByID(ctx context.Context, id string) (User, error)
	UpdateUsername(ctx context.Context, userID, username string) error
	UpdateUserPassword(ctx context.Context, userID, passwordHash string) error
	DeleteUser(ctx context.Context, userID string) error

	InsertPasskey(ctx context.Context, p UserPasskey) error
	PasskeyByID(ctx context.Context, credentialID string) (UserPasskey, error)
	PasskeysByUser(ctx context.Context, userID string) ([]UserPasskey, error)
	UpdatePasskeyUsage(ctx context.Context, credentialID, credentialJSON string, signCount uint32, lastUsedAt time.Time) error
	RenamePasskey(ctx context.Context, userID, credentialID, name string) (bool, error)
	DeletePasskey(ctx context.Context, userID, credentialID string) (bool, error)

	InsertWebAuthnChallenge(ctx context.Context, c WebAuthnChallenge, now time.Time) error
	ConsumeWebAuthnChallenge(ctx context.Context, challengeID, purpose string) (WebAuthnChallenge, error)

	ReplaceRecoveryCodes(ctx context.Context, userID string, codeHashes []string, createdAt time.Time) error
	CountRecoveryCodes(ctx context.Context, userID string) (int, error)
	// HasRecoveryCode reports whether the user holds an unused code with this hash, without consuming it.
	HasRecoveryCode(ctx context.Context, userID, codeHash string) (bool, error)
	ConsumeRecoveryCode(ctx context.Context, userID, codeHash string) (bool, error)

	InsertTeam(ctx context.Context, t Team) error
	Team(ctx context.Context, teamID string) (Team, error)
	TeamsByOwner(ctx context.Context, ownerID string) ([]Team, error)
	UpdateTeam(ctx context.Context, ownerID, teamID, name, colorHex string) error
	TeamInUseByBout(ctx context.Context, ownerID, teamID string) (bool, error)
	DeleteTeam(ctx context.Context, ownerID, teamID string) error
	ReplaceSkaters(ctx context.Context, teamID string, skaters []Skater) error
	Skaters(ctx context.Context, teamID string) ([]Skater, error)
	// SkatersByOwner returns every skater on the owner's teams in one read, ordered by team, then number.
	SkatersByOwner(ctx context.Context, ownerID string) ([]Skater, error)

	InsertBout(ctx context.Context, b Bout) error
	Bout(ctx context.Context, boutID string) (Bout, error)
	BoutByShortCode(ctx context.Context, shortCode string) (Bout, error)
	BoutsByOwner(ctx context.Context, ownerID string) ([]Bout, error)
	UpdateBout(ctx context.Context, boutID, title, venue, eventDate, sanctioningBody string) error
	UpdateBoutRuleset(ctx context.Context, boutID, rulesetID, rulesetJSON string) error
	DeleteBout(ctx context.Context, boutID string) error
	MarkBoutDeleting(ctx context.Context, boutID string) error
	DeleteBoutEventsBatch(ctx context.Context, boutID string, limit int) (int64, error)
	DeleteBoutIdempotencyBatch(ctx context.Context, boutID string, limit int) (int64, error)
	// LockBoutStatus reads the bout FOR UPDATE; only HNSO actions and status transitions take it, never routine NSO commands.
	LockBoutStatus(ctx context.Context, boutID string) (Bout, error)
	UpdateBoutSummary(ctx context.Context, boutID string, s BoutSummary) error
	SetJoinPIN(ctx context.Context, boutID, pin string) error
	InsertBoutTeam(ctx context.Context, boutID string, t BoutTeam) error
	UpdateBoutTeam(ctx context.Context, boutID string, t BoutTeam) error
	BoutTeams(ctx context.Context, boutID string) ([]BoutTeam, error)

	InsertRoleLease(ctx context.Context, boutID string, l RoleLease) error
	RoleLeaseForUpdate(ctx context.Context, boutID, role string) (RoleLease, error)
	RoleLeases(ctx context.Context, boutID string) ([]RoleLease, error)
	UpdateRoleLease(ctx context.Context, boutID string, l RoleLease) error
	BumpAllRoleLeases(ctx context.Context, boutID string) error

	InsertRoleLock(ctx context.Context, l RoleLock) error
	UpdateRoleLock(ctx context.Context, l RoleLock) error
	RoleLock(ctx context.Context, boutID, requestID string) (RoleLock, error)
	RoleLocks(ctx context.Context, boutID string) ([]RoleLock, error)
	CountPendingRoleLocks(ctx context.Context, boutID string) (int, error)

	InsertEvent(ctx context.Context, e Event) error
	EventsSince(ctx context.Context, boutID string, sinceMs int64, limit int) ([]Event, error)
	LatestEventMs(ctx context.Context, boutID string) (int64, error)

	Idempotency(ctx context.Context, boutID, key string) (IdempotencyRecord, bool, error)
	InsertIdempotency(ctx context.Context, boutID string, rec IdempotencyRecord) error
	DeleteExpiredIdempotency(ctx context.Context, before time.Time, limit int) (int64, error)

	UpsertClocks(ctx context.Context, boutID string, clocks []Clock) error
	InsertClockSnapshot(ctx context.Context, boutID string, s ClockSnapshot) error
	LatestClockSnapshot(ctx context.Context, boutID string) (ClockSnapshot, error)
	Timeouts(ctx context.Context, boutID string) ([]Timeout, error)
	PruneClockSnapshots(ctx context.Context, boutID string, keepAfterSeq int64) error
	UpsertJam(ctx context.Context, boutID string, k JamKey, j Jam) error
	DeleteJam(ctx context.Context, boutID string, k JamKey) error
	UpsertJamTeam(ctx context.Context, boutID string, k JamKey, teamID string, jt JamTeam) error
	DeleteJamTeam(ctx context.Context, boutID string, k JamKey, teamID string) error
	ReplaceScoringTrips(ctx context.Context, boutID string, k JamKey, teamID string, trips []ScoringTrip) error
	ReplaceFieldings(ctx context.Context, boutID string, k JamKey, teamID string, fieldings []Fielding) error
	UpsertPenalty(ctx context.Context, boutID string, p Penalty) error
	DeletePenalty(ctx context.Context, boutID, penaltyID string) error
	UpsertTimeout(ctx context.Context, boutID string, t Timeout) error
	DeleteTimeout(ctx context.Context, boutID, timeoutID string) error
	UpsertBoxTrip(ctx context.Context, boutID string, b BoxTrip) error
	DeleteBoxTrip(ctx context.Context, boutID, boxTripID string) error

	UpsertSponsor(ctx context.Context, s Sponsor) error
	Sponsor(ctx context.Context, ownerID, sponsorID string) (Sponsor, error)
	DeleteSponsor(ctx context.Context, ownerID, sponsorID string) error
	SponsorsByOwner(ctx context.Context, ownerID string) ([]Sponsor, error)
	ReplaceBoutSponsors(ctx context.Context, boutID, ownerID string, sponsorIDs []string) error
	BoutSponsorIDs(ctx context.Context, boutID string) ([]string, error)
	// BoutSponsorIDsFor returns each listed bout's sponsor ids in sort order, in one read; bouts without sponsors are absent.
	BoutSponsorIDsFor(ctx context.Context, boutIDs []string) (map[string][]string, error)
	BoutSponsors(ctx context.Context, boutID string) ([]Sponsor, error)

	UpsertStatsbookExport(ctx context.Context, e StatsbookExport) error
	FinishStatsbookExport(ctx context.Context, e StatsbookExport, requestID string) error
	StatsbookExport(ctx context.Context, boutID string) (StatsbookExport, error)
	SaveStatsbookTemplate(ctx context.Context, userID, s3Key string) error
	HasStatsbookTemplate(ctx context.Context, userID string) (bool, error)
	StatsbookTemplateKey(ctx context.Context, userID string) (string, error)
	DeleteStatsbookTemplate(ctx context.Context, userID string) error

	UserKeybindings(ctx context.Context, userID string) (UserKeybindings, error)
	UpsertUserKeybindings(ctx context.Context, userID, bindingsJSON string) error

	UpsertCoachPlan(ctx context.Context, p CoachPlan) error
	CoachPlan(ctx context.Context, boutID, side string) (CoachPlan, error)

	UpsertBoutCoHNSO(ctx context.Context, c BoutCoHNSO) error
	DeleteBoutCoHNSO(ctx context.Context, boutID, userID string) error
	BoutCoHNSOs(ctx context.Context, boutID string) ([]BoutCoHNSO, error)
	IsBoutCoHNSO(ctx context.Context, boutID, userID string) (bool, error)
	BoutsByCoHNSO(ctx context.Context, userID string) ([]Bout, error)
}
