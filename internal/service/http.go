package service

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
)

// HNSOAuthenticator gates role approval behind the Head NSO admin login; the login provider is wired by the entrypoint.
type HNSOAuthenticator interface {
	AuthorizeHNSO(r *http.Request, boutID string) error
}

const maxBodyBytes = 16 << 10

func NewHandler(s *Service, hnso HNSOAuthenticator) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/time", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]int64{"server_now_ms": s.now().UnixMilli()})
	})
	mux.HandleFunc("GET /api/bouts/{code}/public-snapshot", func(w http.ResponseWriter, r *http.Request) {
		snap, err := s.PublicSnapshot(r.Context(), r.PathValue("code"))
		if err != nil {
			writeError(w, err)
			return
		}
		w.Header().Set("Cache-Control", "public, max-age=2")
		writeJSON(w, http.StatusOK, snap)
	})
	mux.HandleFunc("GET /api/bouts/{id}/events", func(w http.ResponseWriter, r *http.Request) {
		afterSeq, err := strconv.ParseInt(r.URL.Query().Get("after_seq"), 10, 64)
		if err != nil || afterSeq < 0 {
			writeJSON(w, http.StatusBadRequest, errorBody{Error: "invalid_request", Message: "after_seq must be a non-negative integer"})
			return
		}
		page, err := s.EventsAfter(r.Context(), r.PathValue("id"), afterSeq)
		if err != nil {
			writeError(w, err)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusOK, page)
	})
	mux.HandleFunc("POST /api/bouts/{id}/commands", func(w http.ResponseWriter, r *http.Request) {
		var cmd Command
		if !decode(w, r, &cmd) {
			return
		}
		token, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		result, err := s.ApplyCommand(r.Context(), token, r.PathValue("id"), r.Header.Get("Idempotency-Key"), cmd)
		if err != nil {
			writeError(w, err)
			return
		}
		if result.Replayed {
			w.Header().Set("Idempotency-Replayed", "true")
		}
		writeJSON(w, http.StatusOK, result)
	})
	mux.HandleFunc("POST /api/bouts/{id}/role-requests", func(w http.ResponseWriter, r *http.Request) {
		var req RoleRequest
		if !decode(w, r, &req) {
			return
		}
		lock, err := s.RequestRole(r.Context(), r.PathValue("id"), req)
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSON(w, http.StatusAccepted, map[string]string{"role": lock.Role, "device_id": lock.DeviceID, "status": lock.Status})
	})
	mux.HandleFunc("POST /api/bouts/{id}/role-locks/approve", func(w http.ResponseWriter, r *http.Request) {
		boutID := r.PathValue("id")
		if hnso == nil || hnso.AuthorizeHNSO(r, boutID) != nil {
			writeJSON(w, http.StatusUnauthorized, errorBody{Error: "hnso_login_required"})
			return
		}
		var req struct {
			Role     string `json:"role"`
			DeviceID string `json:"device_id"`
		}
		if !decode(w, r, &req) {
			return
		}
		approval, err := s.ApproveRole(r.Context(), boutID, req.Role, req.DeviceID)
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"role": approval.Lock.Role, "device_id": approval.Lock.DeviceID, "official_name": approval.Lock.OfficialName,
			"status": approval.Lock.Status, "lease_epoch": approval.Lock.LeaseEpoch, "token": approval.Token,
			"expires_at": approval.ExpiresAt, "revoked_device_ids": approval.RevokedDeviceIDs,
		})
	})
	return mux
}

type errorBody struct {
	Error   string `json:"error"`
	Message string `json:"message,omitempty"`
}

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		writeJSON(w, http.StatusBadRequest, errorBody{Error: "invalid_body", Message: err.Error()})
		return false
	}
	return true
}

func writeError(w http.ResponseWriter, err error) {
	var rejected *RejectedError
	status, code := http.StatusInternalServerError, "internal"
	switch {
	case errors.As(err, &rejected):
		status, code = http.StatusUnprocessableEntity, "rejected"
	case errors.Is(err, ErrInvalidToken):
		status, code = http.StatusUnauthorized, "invalid_token"
	case errors.Is(err, ErrRoleNotPermitted):
		status, code = http.StatusForbidden, "role_not_permitted"
	case errors.Is(err, ErrStaleLease):
		status, code = http.StatusConflict, "stale_lease"
	case errors.Is(err, ErrIdempotencyKeyRequired):
		status, code = http.StatusBadRequest, "idempotency_key_required"
	case errors.Is(err, ErrIdempotencyKeyReused):
		status, code = http.StatusUnprocessableEntity, "idempotency_key_reused"
	case errors.Is(err, ErrUnknownCommand), errors.Is(err, ErrInvalidRoleRequest):
		status, code = http.StatusBadRequest, "invalid_request"
	case errors.Is(err, ErrBoutNotFound), errors.Is(err, ErrRoleRequestNotFound):
		status, code = http.StatusNotFound, "not_found"
	case errors.Is(err, ErrBoutFinal):
		status, code = http.StatusGone, "bout_final"
	}
	body := errorBody{Error: code}
	if status != http.StatusInternalServerError {
		body.Message = err.Error()
	}
	writeJSON(w, status, body)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
