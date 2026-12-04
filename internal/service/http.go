package service

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
)

// HNSOAuthenticator gates role approval, bout sign-off, and NSO-internal reads behind the Head NSO password login; the
// entrypoint wires the login provider.
type HNSOAuthenticator interface {
	AuthorizeHNSO(r *http.Request, boutID string) error
}

type HandlerConfig struct {
	HNSO HNSOAuthenticator
	// OriginVerifySecret, when set, must arrive in X-Origin-Verify; CloudFront adds it, so direct execute-api calls are refused.
	OriginVerifySecret string
}

const (
	maxBodyBytes       = 16 << 10
	originVerifyHeader = "X-Origin-Verify"
)

func NewHandler(s *Service, cfg HandlerConfig) http.Handler {
	mux := http.NewServeMux()
	hnso := func(r *http.Request, boutID string) bool {
		if cfg.HNSO == nil {
			return false
		}
		if err := cfg.HNSO.AuthorizeHNSO(r, boutID); err != nil {
			slog.InfoContext(r.Context(), "hnso authorization refused", "bout_id", boutID, "error", err)
			return false
		}
		return true
	}
	viewer := func(r *http.Request, boutID string) (Viewer, bool) {
		if token, ok := bearerToken(r); ok {
			return Viewer{Token: token}, true
		}
		if hnso(r, boutID) {
			return Viewer{HNSO: true}, true
		}
		return Viewer{}, false
	}

	mux.HandleFunc("GET /api/time", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, r, http.StatusOK, map[string]int64{"server_now_ms": s.now().UnixMilli()})
	})
	mux.HandleFunc("GET /api/bouts/{code}/public-snapshot", func(w http.ResponseWriter, r *http.Request) {
		snap, err := s.PublicSnapshot(r.Context(), r.PathValue("code"))
		if err != nil {
			writeError(w, r, err)
			return
		}
		w.Header().Set("Cache-Control", "public, max-age=2")
		writeJSON(w, r, http.StatusOK, snap)
	})
	mux.HandleFunc("GET /api/bouts/{id}/events", func(w http.ResponseWriter, r *http.Request) {
		boutID := r.PathValue("id")
		v, ok := viewer(r, boutID)
		if !ok {
			writeJSON(w, r, http.StatusUnauthorized, errorBody{Error: "nso_login_required", Message: "send a role token or a Head NSO session"})
			return
		}
		afterSeq, err := strconv.ParseInt(r.URL.Query().Get("after_seq"), 10, 64)
		if err != nil || afterSeq < 0 {
			writeJSON(w, r, http.StatusBadRequest, errorBody{Error: "invalid_request", Message: "after_seq must be a non-negative integer"})
			return
		}
		page, err := s.EventsAfter(r.Context(), v, boutID, afterSeq)
		if err != nil {
			writeError(w, r, err)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, r, http.StatusOK, page)
	})
	mux.HandleFunc("GET /api/bouts/{id}/role-locks", func(w http.ResponseWriter, r *http.Request) {
		boutID := r.PathValue("id")
		v, ok := viewer(r, boutID)
		if !ok {
			writeJSON(w, r, http.StatusUnauthorized, errorBody{Error: "nso_login_required", Message: "send a role token or a Head NSO session"})
			return
		}
		locks, err := s.RoleLocks(r.Context(), v, boutID)
		if err != nil {
			writeError(w, r, err)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, r, http.StatusOK, map[string]any{"bout_id": boutID, "role_locks": locks})
	})
	mux.HandleFunc("POST /api/bouts/{id}/commands", func(w http.ResponseWriter, r *http.Request) {
		token, ok := bearerToken(r)
		if !ok {
			writeError(w, r, ErrInvalidToken)
			return
		}
		var cmd Command
		if !decode(w, r, &cmd) {
			return
		}
		result, err := s.ApplyCommand(r.Context(), token, r.PathValue("id"), r.Header.Get("Idempotency-Key"), cmd)
		if err != nil {
			writeError(w, r, err)
			return
		}
		if result.Replayed {
			w.Header().Set("Idempotency-Replayed", "true")
		}
		writeJSON(w, r, http.StatusOK, result)
	})
	mux.HandleFunc("POST /api/bouts/{id}/role-requests", func(w http.ResponseWriter, r *http.Request) {
		var req RoleRequest
		if !decode(w, r, &req) {
			return
		}
		lock, err := s.RequestRole(r.Context(), r.PathValue("id"), req)
		if err != nil {
			writeError(w, r, err)
			return
		}
		writeJSON(w, r, http.StatusAccepted, map[string]string{"role": lock.Role, "device_id": lock.DeviceID, "status": lock.Status})
	})
	mux.HandleFunc("POST /api/bouts/{id}/role-locks/approve", func(w http.ResponseWriter, r *http.Request) {
		boutID := r.PathValue("id")
		if !hnso(r, boutID) {
			writeJSON(w, r, http.StatusUnauthorized, errorBody{Error: "hnso_login_required"})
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
			writeError(w, r, err)
			return
		}
		writeJSON(w, r, http.StatusOK, map[string]any{
			"role": approval.Lock.Role, "device_id": approval.Lock.DeviceID, "official_name": approval.Lock.OfficialName,
			"status": approval.Lock.Status, "lease_epoch": approval.Lock.LeaseEpoch, "token": approval.Token,
			"expires_at": approval.ExpiresAt, "revoked_device_ids": approval.RevokedDeviceIDs,
		})
	})
	mux.HandleFunc("POST /api/bouts/{id}/finalize", func(w http.ResponseWriter, r *http.Request) {
		boutID := r.PathValue("id")
		if !hnso(r, boutID) {
			writeJSON(w, r, http.StatusUnauthorized, errorBody{Error: "hnso_login_required"})
			return
		}
		delta, err := s.FinalizeBout(r.Context(), boutID)
		if err != nil {
			writeError(w, r, err)
			return
		}
		writeJSON(w, r, http.StatusOK, delta)
	})

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if cfg.OriginVerifySecret != "" &&
			subtle.ConstantTimeCompare([]byte(r.Header.Get(originVerifyHeader)), []byte(cfg.OriginVerifySecret)) != 1 {
			slog.WarnContext(r.Context(), "request bypassed the CDN origin header", "path", r.URL.Path)
			writeJSON(w, r, http.StatusForbidden, errorBody{Error: "forbidden"})
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func bearerToken(r *http.Request) (string, bool) {
	token, found := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !found || token == "" || strings.ContainsAny(token, " \t") {
		return "", false
	}
	return token, true
}

type errorBody struct {
	Error   string `json:"error"`
	Message string `json:"message,omitempty"`
}

// decode accepts exactly one JSON object and reports only which rule the body broke, never decoder internals.
func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	dec.DisallowUnknownFields()
	err := dec.Decode(v)
	if err == nil {
		if dec.Decode(&struct{}{}) != io.EOF {
			err = errors.New("trailing data")
		}
	}
	if err != nil {
		var tooLarge *http.MaxBytesError
		msg := "body must be one JSON object with only the documented fields"
		if errors.As(err, &tooLarge) {
			msg = "body exceeds 16 KiB"
		}
		writeJSON(w, r, http.StatusBadRequest, errorBody{Error: "invalid_body", Message: msg})
		return false
	}
	return true
}

func writeError(w http.ResponseWriter, r *http.Request, err error) {
	var rejected *RejectedError
	status, code := http.StatusInternalServerError, "internal"
	switch {
	case errors.As(err, &rejected):
		status, code = http.StatusUnprocessableEntity, "rejected"
	case errors.Is(err, ErrClockSkew):
		status, code = http.StatusUnprocessableEntity, "clock_skew"
	case errors.Is(err, ErrInvalidToken):
		status, code = http.StatusUnauthorized, "invalid_token"
	case errors.Is(err, ErrRoleNotPermitted):
		status, code = http.StatusForbidden, "role_not_permitted"
	case errors.Is(err, ErrInvalidJoinPIN):
		status, code = http.StatusForbidden, "invalid_join_pin"
	case errors.Is(err, ErrStaleLease):
		status, code = http.StatusConflict, "stale_lease"
	case errors.Is(err, ErrBoutNotOver):
		status, code = http.StatusConflict, "bout_not_over"
	case errors.Is(err, ErrTooManyRoleRequests):
		status, code = http.StatusTooManyRequests, "too_many_requests"
	case errors.Is(err, ErrIdempotencyKeyRequired):
		status, code = http.StatusBadRequest, "idempotency_key_required"
	case errors.Is(err, ErrIdempotencyKeyReused):
		status, code = http.StatusUnprocessableEntity, "idempotency_key_reused"
	case errors.Is(err, ErrUnknownCommand), errors.Is(err, ErrInvalidCommand), errors.Is(err, ErrInvalidRoleRequest):
		status, code = http.StatusBadRequest, "invalid_request"
	case errors.Is(err, ErrBoutNotFound), errors.Is(err, ErrRoleRequestNotFound):
		status, code = http.StatusNotFound, "not_found"
	case errors.Is(err, ErrBoutFinal):
		status, code = http.StatusGone, "bout_final"
	}
	body := errorBody{Error: code}
	if status == http.StatusInternalServerError {
		slog.ErrorContext(r.Context(), "request failed", "method", r.Method, "path", r.URL.Path, "error", err)
	} else {
		body.Message = err.Error()
	}
	writeJSON(w, r, status, body)
}

func writeJSON(w http.ResponseWriter, r *http.Request, status int, v any) {
	body, err := json.Marshal(v)
	if err != nil {
		slog.ErrorContext(r.Context(), "encode response", "path", r.URL.Path, "error", err)
		status, body = http.StatusInternalServerError, []byte(`{"error":"internal"}`)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if _, err := w.Write(append(body, '\n')); err != nil {
		slog.DebugContext(r.Context(), "write response", "path", r.URL.Path, "error", err)
	}
}
