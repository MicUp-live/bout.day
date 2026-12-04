package service

import (
	"context"
	"errors"
	"strings"

	"jamline/internal/store"
)

const (
	RoleSBO  = "sbo"
	RoleJT   = "jt"
	RoleSK1  = "sk1"
	RoleSK2  = "sk2"
	RolePLT1 = "plt1"
	RolePLT2 = "plt2"
	RolePBT  = "pbt"
	RoleHNSO = "hnso"
)

var (
	ErrInvalidRoleRequest  = errors.New("role request needs a known role, a device id, and an official name")
	ErrRoleRequestNotFound = errors.New("no role request exists for this device")
)

func validRole(role string) bool {
	switch role {
	case RoleSBO, RoleJT, RoleSK1, RoleSK2, RolePLT1, RolePLT2, RolePBT, RoleHNSO:
		return true
	}
	return false
}

type RoleRequest struct {
	Role         string `json:"role"`
	DeviceID     string `json:"device_id"`
	OfficialName string `json:"official_name"`
}

type RoleRequestedDelta struct {
	Type         string `json:"type"`
	BoutID       string `json:"bout_id"`
	Role         string `json:"role"`
	DeviceID     string `json:"device_id"`
	OfficialName string `json:"official_name"`
}

// RequestRole queues a named claim for HNSO approval; re-requesting from an already locked device leaves its lease untouched.
func (s *Service) RequestRole(ctx context.Context, boutID string, req RoleRequest) (store.RoleLock, error) {
	req.OfficialName = strings.TrimSpace(req.OfficialName)
	if !validRole(req.Role) || req.DeviceID == "" || len(req.DeviceID) > 128 || req.OfficialName == "" || len(req.OfficialName) > 64 {
		return store.RoleLock{}, ErrInvalidRoleRequest
	}
	var lock store.RoleLock
	var created bool
	err := s.repo.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		created = false
		if err := openBout(ctx, tx, boutID); err != nil {
			return err
		}
		existing, err := tx.RoleLockForUpdate(ctx, boutID, req.Role, req.DeviceID)
		switch {
		case err == nil && existing.Status == store.RoleLocked:
			lock = existing
			return nil
		case err == nil:
			lock = existing
		case errors.Is(err, store.ErrNotFound):
			lock = store.RoleLock{BoutID: boutID, Role: req.Role, DeviceID: req.DeviceID, LeaseEpoch: 1}
		default:
			return err
		}
		lock.OfficialName = req.OfficialName
		lock.Status = store.RolePending
		created = true
		return tx.UpsertRoleLock(ctx, lock)
	})
	if err != nil {
		return store.RoleLock{}, err
	}
	if created {
		s.publish(ctx, boutChannel(boutID, "hnso"), RoleRequestedDelta{
			Type: "role_requested", BoutID: boutID, Role: lock.Role, DeviceID: lock.DeviceID, OfficialName: lock.OfficialName,
		})
	}
	return lock, nil
}

type Approval struct {
	Lock             store.RoleLock
	Token            string
	ExpiresAt        int64
	RevokedDeviceIDs []string
}

type RoleLockedDelta struct {
	Type             string   `json:"type"`
	BoutID           string   `json:"bout_id"`
	Role             string   `json:"role"`
	DeviceID         string   `json:"device_id"`
	OfficialName     string   `json:"official_name"`
	LeaseEpoch       int64    `json:"lease_epoch"`
	RevokedDeviceIDs []string `json:"revoked_device_ids"`
}

// ApproveRole locks the requesting device and bumps the role's lease_epoch past every earlier lease, which is also how
// Transfer Master Clock fences the previous SBO laptop: its token still verifies but no longer matches the locked row.
func (s *Service) ApproveRole(ctx context.Context, boutID, role, deviceID string) (Approval, error) {
	if !validRole(role) || deviceID == "" {
		return Approval{}, ErrInvalidRoleRequest
	}
	var approval Approval
	err := s.repo.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		approval = Approval{}
		if err := openBout(ctx, tx, boutID); err != nil {
			return err
		}
		locks, err := tx.RoleLocksForUpdate(ctx, boutID, role)
		if err != nil {
			return err
		}
		target := -1
		var maxEpoch int64
		for i, l := range locks {
			maxEpoch = max(maxEpoch, l.LeaseEpoch)
			if l.DeviceID == deviceID {
				target = i
			}
		}
		if target < 0 {
			return ErrRoleRequestNotFound
		}
		for i, l := range locks {
			if i == target || l.Status != store.RoleLocked {
				continue
			}
			l.Status = store.RoleRevoked
			if err := tx.UpsertRoleLock(ctx, l); err != nil {
				return err
			}
			approval.RevokedDeviceIDs = append(approval.RevokedDeviceIDs, l.DeviceID)
		}
		approval.Lock = locks[target]
		approval.Lock.Status = store.RoleLocked
		approval.Lock.LeaseEpoch = maxEpoch + 1
		return tx.UpsertRoleLock(ctx, approval.Lock)
	})
	if err != nil {
		return Approval{}, err
	}
	now := s.now()
	approval.ExpiresAt = now.Add(roleTokenTTL).Unix()
	approval.Token, err = s.tokens.mint(Claims{
		BoutID: boutID, Role: role, DeviceID: deviceID, OfficialName: approval.Lock.OfficialName,
		LeaseEpoch: approval.Lock.LeaseEpoch, IssuedAt: now.Unix(), ExpiresAt: approval.ExpiresAt,
	})
	if err != nil {
		return Approval{}, err
	}
	s.publish(ctx, boutChannel(boutID, "nso"), RoleLockedDelta{
		Type: "role_locked", BoutID: boutID, Role: role, DeviceID: deviceID, OfficialName: approval.Lock.OfficialName,
		LeaseEpoch: approval.Lock.LeaseEpoch, RevokedDeviceIDs: approval.RevokedDeviceIDs,
	})
	return approval, nil
}

func openBout(ctx context.Context, tx store.Tx, boutID string) error {
	bout, err := tx.GetBout(ctx, boutID)
	if errors.Is(err, store.ErrNotFound) {
		return ErrBoutNotFound
	}
	if err != nil {
		return err
	}
	if bout.Status == store.BoutFinal {
		return ErrBoutFinal
	}
	return nil
}
