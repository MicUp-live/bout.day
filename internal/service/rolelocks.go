package service

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"strings"
	"sync"
	"time"

	"jamline/internal/engine"
	"jamline/internal/store"
)

const (
	RoleSBO    = "sbo"
	RoleJT     = "jt"
	RoleSK     = "sk"
	RoleSK1    = "sk1"
	RoleSK2    = "sk2"
	RolePLT    = "plt"
	RolePLT1   = "plt1"
	RolePLT2   = "plt2"
	RolePT     = "pt"
	RolePT1    = "pt1"
	RolePT2    = "pt2"
	RolePBT    = "pbt"
	RoleHNSO   = "hnso"
	RoleCoach1 = "coach1"
	RoleCoach2 = "coach2"
)

var (
	ErrInvalidRoleRequest  = errors.New("role request needs a station role, a device id, and an official name")
	ErrRoleRequestNotFound = errors.New("role request does not exist")
	ErrRoleRequestRevoked  = errors.New("role request was revoked, superseded, or the bout is final")
	ErrInvalidJoinPIN      = errors.New("join pin does not match the bout")
	ErrTooManyRoleRequests = errors.New("too many pending role requests for this bout; ask the Head NSO to approve or decline some")
	ErrTooManyPINAttempts  = errors.New("too many invalid join pin attempts; wait before trying again")
)

// maxPendingPerBout caps unapproved claims so an unauthenticated caller holding the QR cannot flood the approval queue.
const (
	maxPendingPerBout    = 25
	maxFailedPINAttempts = 10
	pinFailWindow        = time.Minute
	maxTrackedPINBouts   = 1024
)

type pinFailEntry struct {
	count       int
	windowStart time.Time
}

type pinTracker struct {
	mu     sync.Mutex
	bouts  map[string]pinFailEntry
	limit  int
	window time.Duration
}

func (p *pinTracker) params() (int, time.Duration) {
	limit := p.limit
	if limit <= 0 {
		limit = maxFailedPINAttempts
	}
	window := p.window
	if window <= 0 {
		window = pinFailWindow
	}
	return limit, window
}

func (p *pinTracker) evictIfFullLocked(key string, now time.Time, limit int, window time.Duration) {
	if len(p.bouts) < maxTrackedPINBouts {
		return
	}
	if _, exists := p.bouts[key]; exists {
		return
	}
	for id, e := range p.bouts {
		if now.Sub(e.windowStart) >= window {
			delete(p.bouts, id)
		}
	}
	if len(p.bouts) < maxTrackedPINBouts {
		return
	}
	// Evict the oldest unlocked entry first so spraying fake keys cannot wipe active lockouts.
	var victim string
	var oldest time.Time
	hasUnlocked := false
	for id, e := range p.bouts {
		unlocked := e.count < limit
		if unlocked && (!hasUnlocked || e.windowStart.Before(oldest)) {
			hasUnlocked = true
			victim = id
			oldest = e.windowStart
		} else if !hasUnlocked && (victim == "" || e.windowStart.Before(oldest)) {
			victim = id
			oldest = e.windowStart
		}
	}
	if victim != "" {
		delete(p.bouts, victim)
	}
}

func (p *pinTracker) isLocked(boutID string, now time.Time) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	limit, window := p.params()
	e, ok := p.bouts[boutID]
	if !ok {
		return false
	}
	if now.Sub(e.windowStart) >= window {
		delete(p.bouts, boutID)
		return false
	}
	return e.count >= limit
}

func (p *pinTracker) recordFailure(boutID string, now time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	limit, window := p.params()
	if p.bouts == nil {
		p.bouts = make(map[string]pinFailEntry)
	}
	p.evictIfFullLocked(boutID, now, limit, window)
	e, ok := p.bouts[boutID]
	if !ok || now.Sub(e.windowStart) >= window {
		p.bouts[boutID] = pinFailEntry{count: 1, windowStart: now}
		return
	}
	e.count++
	p.bouts[boutID] = e
}

func (p *pinTracker) allow(key string, now time.Time) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	limit, window := p.params()
	if p.bouts == nil {
		p.bouts = make(map[string]pinFailEntry)
	}
	if e, ok := p.bouts[key]; ok && now.Sub(e.windowStart) < window {
		if e.count >= limit {
			return false
		}
		e.count++
		p.bouts[key] = e
		return true
	}
	p.evictIfFullLocked(key, now, limit, window)
	p.bouts[key] = pinFailEntry{count: 1, windowStart: now}
	return true
}

func (p *pinTracker) clear(boutID string) {
	p.mu.Lock()
	delete(p.bouts, boutID)
	p.mu.Unlock()
}

func leaseRoleValid(role string) bool {
	for _, r := range LeaseRoles {
		if r == role {
			return true
		}
	}
	return false
}

func isCoachRole(role string) bool {
	return role == RoleCoach1 || role == RoleCoach2
}

func coachSide(role string) (engine.TeamSide, string, bool) {
	switch role {
	case RoleCoach1:
		return engine.Home, "home", true
	case RoleCoach2:
		return engine.Away, "away", true
	default:
		return 0, "", false
	}
}

func requestableRoleValid(role string) bool {
	return leaseRoleValid(role) || isCoachRole(role)
}

type RoleRequest struct {
	Role         string `json:"role"`
	DeviceID     string `json:"device_id"`
	OfficialName string `json:"official_name"`
	JoinPIN      string `json:"join_pin"`
}

type RoleRequestCreated struct {
	RequestID   string `json:"request_id"`
	ClaimSecret string `json:"claim_secret"`
}

type RoleRequestedDelta struct {
	Type         string `json:"type"`
	BoutID       string `json:"bout_id"`
	RequestID    string `json:"request_id"`
	Role         string `json:"role"`
	OfficialName string `json:"official_name"`
}

// RequestRole queues a named claim for Head NSO approval. Only SHA-256(claim_secret) is stored; the device keeps the
// secret and polls with it, so nobody else who saw the request id can collect the role token.
func (s *Service) RequestRole(ctx context.Context, boutID string, req RoleRequest) (RoleRequestCreated, error) {
	req.OfficialName = strings.TrimSpace(req.OfficialName)
	if !requestableRoleValid(req.Role) || req.DeviceID == "" || len(req.DeviceID) > 128 || req.OfficialName == "" || len(req.OfficialName) > 64 ||
		len(req.JoinPIN) > 64 {
		return RoleRequestCreated{}, ErrInvalidRoleRequest
	}
	if s.pinLimiter.isLocked(boutID, s.now()) {
		return RoleRequestCreated{}, ErrTooManyPINAttempts
	}
	created := RoleRequestCreated{RequestID: "rq_" + randomHex(10), ClaimSecret: randomHex(24)}
	err := s.repo.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		bout, err := visibleBout(tx.Bout(ctx, boutID))
		if errors.Is(err, store.ErrNotFound) {
			return ErrBoutNotFound
		}
		if err != nil {
			return err
		}
		if bout.Status == store.BoutFinal {
			return ErrBoutFinal
		}
		if subtle.ConstantTimeCompare([]byte(req.JoinPIN), []byte(bout.JoinPIN)) != 1 {
			return ErrInvalidJoinPIN
		}
		pending, err := tx.CountPendingRoleLocks(ctx, boutID)
		if err != nil {
			return err
		}
		if pending >= maxPendingPerBout {
			return ErrTooManyRoleRequests
		}
		return tx.InsertRoleLock(ctx, store.RoleLock{
			BoutID: boutID, RequestID: created.RequestID, ClaimSecretHash: sha256Hex(created.ClaimSecret), Role: req.Role,
			DeviceID: req.DeviceID, OfficialName: req.OfficialName, Status: store.RolePending,
		})
	})
	if errors.Is(err, ErrInvalidJoinPIN) {
		s.pinLimiter.recordFailure(boutID, s.now())
	} else if err == nil {
		s.pinLimiter.clear(boutID)
	}
	if err != nil {
		return RoleRequestCreated{}, err
	}
	s.publish(ctx, HNSOChannel(boutID), RoleRequestedDelta{
		Type: "role_requested", BoutID: boutID, RequestID: created.RequestID, Role: req.Role, OfficialName: req.OfficialName,
	})
	return created, nil
}

type ClaimStatus struct {
	Status       string `json:"status"`
	Role         string `json:"role,omitempty"`
	OfficialName string `json:"official_name,omitempty"`
	LeaseEpoch   int64  `json:"lease_epoch,omitempty"`
	Token        string `json:"token,omitempty"`
	ExpiresAt    int64  `json:"expires_at,omitempty"`
}

// PollRoleRequest answers the device's claim poll: pending (202), locked with a freshly minted scoped token (200), or
// revoked (410). A token is minted only while this request still holds the station's current lease.
func (s *Service) PollRoleRequest(ctx context.Context, boutID, requestID, claimSecret string) (ClaimStatus, error) {
	var out ClaimStatus
	var lock store.RoleLock
	err := s.repo.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		var err error
		out, lock, err = resolveClaimStatus(ctx, tx, boutID, requestID, claimSecret)
		return err
	})
	if err != nil || out.Status != store.RoleLocked {
		return out, err
	}
	now := s.now()
	out.ExpiresAt = now.Add(roleTokenTTL).Unix()
	out.Token, err = s.tokens.mint(Claims{
		BoutID: boutID, Role: lock.Role, DeviceID: lock.DeviceID, RequestID: lock.RequestID,
		OfficialName: lock.OfficialName, LeaseEpoch: lock.LeaseEpoch, IssuedAt: now.Unix(), ExpiresAt: out.ExpiresAt,
	})
	return out, err
}

func resolveClaimStatus(ctx context.Context, tx store.Tx, boutID, requestID, claimSecret string) (ClaimStatus, store.RoleLock, error) {
	lock, err := tx.RoleLock(ctx, boutID, requestID)
	if errors.Is(err, store.ErrNotFound) {
		return ClaimStatus{}, store.RoleLock{}, ErrRoleRequestNotFound
	}
	if err != nil {
		return ClaimStatus{}, store.RoleLock{}, err
	}
	if subtle.ConstantTimeCompare([]byte(sha256Hex(claimSecret)), []byte(lock.ClaimSecretHash)) != 1 {
		return ClaimStatus{}, store.RoleLock{}, ErrRoleRequestNotFound
	}
	bout, err := visibleBout(tx.Bout(ctx, boutID))
	if errors.Is(err, store.ErrNotFound) {
		return ClaimStatus{}, store.RoleLock{}, ErrBoutNotFound
	}
	if err != nil {
		return ClaimStatus{}, store.RoleLock{}, err
	}
	out := ClaimStatus{Role: lock.Role, OfficialName: lock.OfficialName}
	if bout.Status == store.BoutFinal || lock.Status == store.RoleRevoked {
		out.Status = store.RoleRevoked
		return out, lock, nil
	}
	if lock.Status == store.RolePending {
		out.Status = store.RolePending
		return out, lock, nil
	}
	if isCoachRole(lock.Role) {
		out.Status, out.LeaseEpoch = store.RoleLocked, lock.LeaseEpoch
		return out, lock, nil
	}
	leases, err := tx.RoleLeases(ctx, boutID)
	if err != nil {
		return ClaimStatus{}, store.RoleLock{}, err
	}
	out.Status = store.RoleRevoked
	for _, l := range leases {
		if l.Role == lock.Role && l.ActiveDeviceID == lock.DeviceID && l.LeaseEpoch == lock.LeaseEpoch {
			out.Status, out.LeaseEpoch = store.RoleLocked, lock.LeaseEpoch
		}
	}
	return out, lock, nil
}

type RoleLockedDelta struct {
	Type         string `json:"type"`
	BoutID       string `json:"bout_id"`
	Role         string `json:"role"`
	OfficialName string `json:"official_name"`
	LeaseEpoch   int64  `json:"lease_epoch"`
	DeviceID     string `json:"device_id,omitempty"`
}

type RoleLockView struct {
	RequestID    string `json:"request_id"`
	Role         string `json:"role"`
	DeviceID     string `json:"device_id"`
	OfficialName string `json:"official_name"`
	Status       string `json:"status"`
	LeaseEpoch   int64  `json:"lease_epoch"`
}

func lockView(l store.RoleLock) RoleLockView {
	return RoleLockView{RequestID: l.RequestID, Role: l.Role, DeviceID: l.DeviceID, OfficialName: l.OfficialName, Status: l.Status, LeaseEpoch: l.LeaseEpoch}
}

// ApproveRole locks the request's device onto the station: it takes the bout status row and the station lease FOR UPDATE,
// revokes whoever held the station, and bumps lease_epoch, which is also how Transfer Master Clock fences the previous
// SBO laptop: its token still verifies but no longer matches the lease.
func (s *Service) ApproveRole(ctx context.Context, sess Session, boutID, requestID string) (RoleLockView, error) {
	var view RoleLockView
	err := s.repo.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		var err error
		view, err = approveRoleTx(ctx, tx, sess, boutID, requestID)
		return err
	})
	if err != nil {
		return RoleLockView{}, err
	}
	delta := RoleLockedDelta{Type: "role_locked", BoutID: boutID, Role: view.Role, OfficialName: view.OfficialName, LeaseEpoch: view.LeaseEpoch}
	if !isCoachRole(view.Role) {
		s.publish(ctx, NSOChannel(boutID), delta)
	}
	delta.DeviceID = view.DeviceID
	s.publish(ctx, HNSOChannel(boutID), delta)
	return view, nil
}

func approveRoleTx(ctx context.Context, tx store.Tx, sess Session, boutID, requestID string) (RoleLockView, error) {
	bout, err := ownedBout(ctx, tx, sess, boutID, true)
	if err != nil {
		return RoleLockView{}, err
	}
	if bout.Status == store.BoutFinal {
		return RoleLockView{}, ErrBoutFinal
	}
	lock, err := tx.RoleLock(ctx, boutID, requestID)
	if errors.Is(err, store.ErrNotFound) {
		return RoleLockView{}, ErrRoleRequestNotFound
	}
	if err != nil {
		return RoleLockView{}, err
	}
	if lock.Status == store.RoleRevoked {
		return RoleLockView{}, ErrRoleRequestRevoked
	}
	if isCoachRole(lock.Role) {
		// Coaches are multi-device read-only roles: approving one never takes a station lease or revokes teammates.
		lock.Status = store.RoleLocked
		if lock.LeaseEpoch == 0 {
			lock.LeaseEpoch = 1
		}
		return lockView(lock), tx.UpdateRoleLock(ctx, lock)
	}
	return approveStationLock(ctx, tx, boutID, lock)
}

func approveStationLock(ctx context.Context, tx store.Tx, boutID string, lock store.RoleLock) (RoleLockView, error) {
	lease, err := tx.RoleLeaseForUpdate(ctx, boutID, lock.Role)
	if err != nil {
		return RoleLockView{}, err
	}
	locks, err := tx.RoleLocks(ctx, boutID)
	if err != nil {
		return RoleLockView{}, err
	}
	for _, l := range locks {
		if l.Role == lock.Role && l.Status == store.RoleLocked && l.RequestID != lock.RequestID {
			l.Status = store.RoleRevoked
			if err := tx.UpdateRoleLock(ctx, l); err != nil {
				return RoleLockView{}, err
			}
		}
	}
	lease.LeaseEpoch++
	lease.ActiveDeviceID = lock.DeviceID
	if err := tx.UpdateRoleLease(ctx, boutID, lease); err != nil {
		return RoleLockView{}, err
	}
	lock.Status, lock.LeaseEpoch = store.RoleLocked, lease.LeaseEpoch
	return lockView(lock), tx.UpdateRoleLock(ctx, lock)
}

type RevokeRequest struct {
	RequestID string `json:"request_id,omitempty"`
	Role      string `json:"role,omitempty"`
}

// RevokeRole declines a pending request or frees a station; freeing bumps lease_epoch so the old device is fenced at once.
func (s *Service) RevokeRole(ctx context.Context, sess Session, boutID string, req RevokeRequest) error {
	if (req.RequestID == "") == (req.Role == "") || req.Role != "" && !leaseRoleValid(req.Role) {
		return ErrInvalidRoleRequest
	}
	var role string
	err := s.repo.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		var err error
		role, err = revokeRoleTx(ctx, tx, sess, boutID, req)
		return err
	})
	if err == nil && role != "" && !isCoachRole(role) {
		s.publish(ctx, NSOChannel(boutID), map[string]string{"type": "role_revoked", "bout_id": boutID, "role": role})
	}
	return err
}

func revokeRoleTx(ctx context.Context, tx store.Tx, sess Session, boutID string, req RevokeRequest) (string, error) {
	if _, err := ownedBout(ctx, tx, sess, boutID, true); err != nil {
		return "", err
	}
	locks, err := tx.RoleLocks(ctx, boutID)
	if err != nil {
		return "", err
	}
	role := req.Role
	if req.RequestID != "" {
		var done bool
		role, done, err = revokeByRequest(ctx, tx, locks, req.RequestID)
		if err != nil || done {
			return role, err
		}
	}
	lease, err := tx.RoleLeaseForUpdate(ctx, boutID, role)
	if err != nil {
		return "", err
	}
	lease.LeaseEpoch++
	lease.ActiveDeviceID = ""
	if err := tx.UpdateRoleLease(ctx, boutID, lease); err != nil {
		return "", err
	}
	for _, l := range locks {
		if l.Role == role && l.Status == store.RoleLocked {
			l.Status = store.RoleRevoked
			if err := tx.UpdateRoleLock(ctx, l); err != nil {
				return "", err
			}
		}
	}
	return role, nil
}

func revokeByRequest(ctx context.Context, tx store.Tx, locks []store.RoleLock, requestID string) (string, bool, error) {
	for _, l := range locks {
		if l.RequestID != requestID {
			continue
		}
		// Already-revoked requests are idempotent no-ops so stale retries never evict the station's current holder.
		if l.Status == store.RoleRevoked {
			return "", true, nil
		}
		if l.Status == store.RolePending || isCoachRole(l.Role) {
			l.Status = store.RoleRevoked
			return l.Role, true, tx.UpdateRoleLock(ctx, l)
		}
		return l.Role, false, nil
	}
	return "", false, ErrRoleRequestNotFound
}

type StationView struct {
	Role         string `json:"role"`
	LeaseEpoch   int64  `json:"lease_epoch"`
	DeviceID     string `json:"device_id,omitempty"`
	OfficialName string `json:"official_name,omitempty"`
}

type RoleLocksView struct {
	BoutID   string         `json:"bout_id"`
	Status   string         `json:"status"`
	JoinPIN  string         `json:"join_pin"`
	Stations []StationView  `json:"stations"`
	Requests []RoleLockView `json:"requests"`
}

func (s *Service) RoleLocks(ctx context.Context, sess Session, boutID string) (RoleLocksView, error) {
	var v RoleLocksView
	err := s.repo.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		bout, err := ownedBout(ctx, tx, sess, boutID, false)
		if err != nil {
			return err
		}
		v = RoleLocksView{BoutID: boutID, Status: bout.Status, JoinPIN: bout.JoinPIN, Stations: []StationView{}, Requests: []RoleLockView{}}
		leases, err := tx.RoleLeases(ctx, boutID)
		if err != nil {
			return err
		}
		locks, err := tx.RoleLocks(ctx, boutID)
		if err != nil {
			return err
		}
		for _, l := range leases {
			st := StationView{Role: l.Role, LeaseEpoch: l.LeaseEpoch, DeviceID: l.ActiveDeviceID}
			for _, lk := range locks {
				if lk.Role == l.Role && lk.Status == store.RoleLocked && lk.DeviceID == l.ActiveDeviceID && lk.LeaseEpoch == l.LeaseEpoch {
					st.OfficialName = lk.OfficialName
				}
			}
			v.Stations = append(v.Stations, st)
		}
		for _, lk := range locks {
			v.Requests = append(v.Requests, lockView(lk))
		}
		return nil
	})
	return v, err
}

type TokenGrant struct {
	Token     string `json:"token"`
	Role      string `json:"role"`
	ExpiresAt int64  `json:"expires_at"`
}

func auditHandle(user store.User) string {
	// Keep legacy email logins out of permanent audit history and handles out of live events.
	if _, domain, ok := strings.Cut(user.Email, "@"); ok && strings.Contains(domain, ".") {
		return ""
	}
	return user.Email
}

// HNSOToken mints the logged-in owner's (or co-HNSO's) scoped hnso JWT for AllRoles mode, the /hnso channel,
// and read-only post-bout stats review; commands still check bout.Status != final.
func (s *Service) HNSOToken(ctx context.Context, sess Session, boutID string) (TokenGrant, error) {
	var user store.User
	err := s.repo.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		if _, err := ownedBout(ctx, tx, sess, boutID, false); err != nil {
			return err
		}
		var err error
		user, err = tx.UserByID(ctx, sess.UserID)
		return err
	})
	if err != nil {
		return TokenGrant{}, err
	}
	now := s.now()
	g := TokenGrant{Role: RoleHNSO, ExpiresAt: now.Add(roleTokenTTL).Unix()}
	g.Token, err = s.tokens.mint(Claims{
		BoutID: boutID, Role: RoleHNSO, DeviceID: "hnso:" + sess.UserID, OfficialName: "Head NSO", LeaseEpoch: 1,
		AuditHandle: auditHandle(user),
		IssuedAt:    now.Unix(), ExpiresAt: g.ExpiresAt,
	})
	return g, err
}

func (s *Service) RotatePIN(ctx context.Context, sess Session, boutID string) (string, error) {
	pin := newJoinPIN()
	err := s.repo.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		bout, err := ownedBout(ctx, tx, sess, boutID, true)
		if err != nil {
			return err
		}
		if bout.Status == store.BoutFinal {
			return ErrBoutFinal
		}
		return tx.SetJoinPIN(ctx, boutID, pin)
	})
	if err == nil {
		s.pinLimiter.clear(boutID)
	}
	return pin, err
}

type BoutFinalDelta struct {
	Type   string `json:"type"`
	BoutID string `json:"bout_id"`
	Score  Score  `json:"score"`
}

// FinalizeBout is the Head NSO sign-off: it sets status final and bumps every station's lease_epoch in one transaction,
// so no NSO command that read the old epoch can commit after it.
func (s *Service) FinalizeBout(ctx context.Context, sess Session, boutID string) (BoutFinalDelta, error) {
	return s.finalizeBout(ctx, sess, boutID, false)
}

func (s *Service) finishAndAudit(ctx context.Context, tx store.Tx, sess Session, bout store.Bout, force bool) (*liveBout, error) {
	if bout.Status == store.BoutFinal {
		return nil, ErrBoutFinal
	}
	r, err := loadBout(ctx, tx, bout)
	if err != nil {
		return nil, err
	}
	early := r.game.State().Phase != engine.PhaseRegulationEnded
	if early {
		if !force {
			return nil, ErrBoutNotOver
		}
		r.atMs = max(s.now().UnixMilli(), r.game.LastCommandMs())
		if err := r.game.FinishEarly(r.atMs); err != nil {
			return nil, err
		}
		if err := r.persist(ctx, tx, bout.ID); err != nil {
			return nil, err
		}
	}
	ms := max(s.now().UnixMilli(), r.lastTs+1)
	user, err := tx.UserByID(ctx, sess.UserID)
	if err != nil {
		return nil, err
	}
	claims := Claims{BoutID: bout.ID, Role: RoleHNSO, OfficialName: "Head NSO", DeviceID: "hnso:" + sess.UserID, AuditHandle: auditHandle(user)}
	cmd := Command{Type: "finalize_bout", AtMs: ms}
	activity := activityBefore(r.game, cmd, claims)
	if early {
		activity.flag("early_finalization")
	}
	if err := insertAuditEvent(ctx, tx, cmd.Type, newUUIDv7(ms), ms, claims, recordedCommand{cmd, activity}); err != nil {
		return nil, err
	}
	return r, nil
}

func (s *Service) finalizeBout(ctx context.Context, sess Session, boutID string, force bool) (BoutFinalDelta, error) {
	var delta BoutFinalDelta
	job := StatsbookJob{BoutID: boutID, UserID: sess.UserID, RequestID: rand.Text()}
	queued := false
	err := s.repo.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		queued = false
		bout, err := ownedBout(ctx, tx, sess, boutID, true)
		if err != nil {
			return err
		}
		r, err := s.finishAndAudit(ctx, tx, sess, bout, force)
		if err != nil {
			return err
		}
		st := r.game.State()
		score := r.game.Score()
		delta = BoutFinalDelta{Type: "bout_final", BoutID: boutID, Score: Score{Home: score.Home, Away: score.Away}}
		if err := tx.BumpAllRoleLeases(ctx, boutID); err != nil {
			return err
		}
		if s.statsbooks != nil {
			err := s.queueStatsbook(ctx, tx, &job, bout.OwnerID)
			if err != nil && !errors.Is(err, ErrStatsbookTemplateRequired) {
				return err
			}
			queued = err == nil
		}
		return tx.UpdateBoutSummary(ctx, boutID, store.BoutSummary{
			Status: store.BoutFinal, CurrentPeriod: st.Period, CurrentJam: st.Jam, InOvertime: st.InOvertime, InSuddenScore: st.InSuddenScoring,
		})
	})
	if err != nil {
		return BoutFinalDelta{}, err
	}
	s.publish(ctx, PublicChannel(boutID), delta)
	s.publish(ctx, NSOChannel(boutID), delta)
	if queued {
		_ = s.enqueueStatsbook(ctx, job)
	}
	return delta, nil
}
