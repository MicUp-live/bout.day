package service

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"
)

type HandlerConfig struct {
	// OriginVerifySecret, when set, must arrive in X-Origin-Verify; CloudFront adds it, so direct execute-api calls are refused.
	OriginVerifySecret string
	// SiteOrigin is the browser origin (https://jamline.app) cookie mutations must come from. CloudFront does not forward
	// the viewer Host header, so the request's own Host cannot stand in for it in AWS; empty means compare against Host.
	SiteOrigin string
	// InsecureCookies omits the Secure attribute on session cookies for plain-HTTP local LAN operation (cmd/local).
	InsecureCookies bool
}

const (
	maxBodyBytes       = 16 << 10
	originVerifyHeader = "X-Origin-Verify"
	claimSecretHeader  = "X-Claim-Secret"
)

type errorBody struct {
	Error   string `json:"error"`
	Message string `json:"message,omitempty"`
}

func NewHandler(s *Service, cfg HandlerConfig) http.Handler {
	mux := http.NewServeMux()

	// session resolves the HNSO cookie; cookie-authenticated mutations must also prove same-origin with a JSON body,
	// which a cross-site form post or simple fetch cannot do.
	session := func(w http.ResponseWriter, r *http.Request) (Session, bool) {
		c, err := r.Cookie(SessionCookie)
		if err != nil {
			writeJSON(w, r, http.StatusUnauthorized, errorBody{Error: "UNAUTHORIZED", Message: ErrNoSession.Error()})
			return Session{}, false
		}
		sess, err := s.VerifySession(c.Value)
		if err != nil {
			writeJSON(w, r, http.StatusUnauthorized, errorBody{Error: "UNAUTHORIZED", Message: ErrNoSession.Error()})
			return Session{}, false
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead && !sameOrigin(r, cfg.SiteOrigin) {
			writeJSON(w, r, http.StatusForbidden, errorBody{Error: "CSRF_REJECTED", Message: "cookie mutations must be same-origin application/json"})
			return Session{}, false
		}
		return sess, true
	}
	hnso := func(h func(w http.ResponseWriter, r *http.Request, sess Session)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if sess, ok := session(w, r); ok {
				h(w, r, sess)
			}
		}
	}
	respond := func(w http.ResponseWriter, r *http.Request, status int, v any, err error) {
		if err != nil {
			writeError(w, r, err)
			return
		}
		writeJSON(w, r, status, v)
	}

	mux.HandleFunc("GET /api/time", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, r, http.StatusOK, map[string]int64{"server_now_ms": s.now().UnixMilli()})
	})

	authed := func(w http.ResponseWriter, r *http.Request, u User, err error) {
		if err != nil {
			writeError(w, r, err)
			return
		}
		value, exp := s.MintSession(u.ID)
		http.SetCookie(w, &http.Cookie{
			Name: SessionCookie, Value: value, Path: "/", Expires: exp, MaxAge: int(time.Until(exp).Seconds()),
			HttpOnly: true, Secure: !cfg.InsecureCookies, SameSite: http.SameSiteLaxMode,
		})
		writeJSON(w, r, http.StatusOK, u)
	}
	type credentials struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	mux.HandleFunc("POST /api/auth/register", func(w http.ResponseWriter, r *http.Request) {
		var c credentials
		if !sameOriginOrReject(w, r, cfg.SiteOrigin) || !decode(w, r, &c) {
			return
		}
		u, err := s.Register(r.Context(), c.Email, c.Password)
		authed(w, r, u, err)
	})
	mux.HandleFunc("POST /api/auth/login", func(w http.ResponseWriter, r *http.Request) {
		var c credentials
		if !sameOriginOrReject(w, r, cfg.SiteOrigin) || !decode(w, r, &c) {
			return
		}
		u, err := s.Login(r.Context(), c.Email, c.Password)
		authed(w, r, u, err)
	})
	mux.HandleFunc("POST /api/auth/logout", func(w http.ResponseWriter, r *http.Request) {
		if !sameOriginOrReject(w, r, cfg.SiteOrigin) {
			return
		}
		http.SetCookie(w, &http.Cookie{Name: SessionCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, Secure: !cfg.InsecureCookies, SameSite: http.SameSiteLaxMode})
		writeJSON(w, r, http.StatusOK, map[string]bool{"signed_out": true})
	})
	mux.HandleFunc("GET /api/auth/me", hnso(func(w http.ResponseWriter, r *http.Request, sess Session) {
		w.Header().Set("Cache-Control", "no-store")
		u, err := s.Me(r.Context(), sess)
		respond(w, r, http.StatusOK, u, err)
	}))

	mux.HandleFunc("GET /api/teams", hnso(func(w http.ResponseWriter, r *http.Request, sess Session) {
		teams, err := s.Teams(r.Context(), sess)
		respond(w, r, http.StatusOK, map[string]any{"teams": teams}, err)
	}))
	mux.HandleFunc("POST /api/teams", hnso(func(w http.ResponseWriter, r *http.Request, sess Session) {
		var in TeamInput
		if decode(w, r, &in) {
			t, err := s.CreateTeam(r.Context(), sess, in)
			respond(w, r, http.StatusCreated, t, err)
		}
	}))
	mux.HandleFunc("PUT /api/teams/{id}/roster", hnso(func(w http.ResponseWriter, r *http.Request, sess Session) {
		var in struct {
			Skaters []SkaterInput `json:"skaters"`
		}
		if decode(w, r, &in) {
			t, err := s.ReplaceRoster(r.Context(), sess, r.PathValue("id"), in.Skaters)
			respond(w, r, http.StatusOK, t, err)
		}
	}))

	mux.HandleFunc("GET /api/bouts", hnso(func(w http.ResponseWriter, r *http.Request, sess Session) {
		bouts, err := s.Bouts(r.Context(), sess)
		respond(w, r, http.StatusOK, map[string]any{"bouts": bouts}, err)
	}))
	mux.HandleFunc("POST /api/bouts", hnso(func(w http.ResponseWriter, r *http.Request, sess Session) {
		var in BoutInput
		if decode(w, r, &in) {
			b, err := s.CreateBout(r.Context(), sess, in)
			respond(w, r, http.StatusCreated, b, err)
		}
	}))
	mux.HandleFunc("GET /api/bouts/{id}", hnso(func(w http.ResponseWriter, r *http.Request, sess Session) {
		w.Header().Set("Cache-Control", "no-store")
		b, err := s.Bout(r.Context(), sess, r.PathValue("id"))
		respond(w, r, http.StatusOK, b, err)
	}))
	mux.HandleFunc("PUT /api/bouts/{id}/sponsors", hnso(func(w http.ResponseWriter, r *http.Request, sess Session) {
		var in struct {
			SponsorIDs []string `json:"sponsor_ids"`
		}
		if decode(w, r, &in) {
			err := s.SetBoutSponsors(r.Context(), sess, r.PathValue("id"), in.SponsorIDs)
			respond(w, r, http.StatusOK, map[string]any{"sponsor_ids": in.SponsorIDs}, err)
		}
	}))

	mux.HandleFunc("GET /api/bouts/{code}/public-snapshot", func(w http.ResponseWriter, r *http.Request) {
		snap, err := s.PublicSnapshot(r.Context(), r.PathValue("code"))
		if err == nil {
			w.Header().Set("Cache-Control", "public, max-age=2")
		}
		respond(w, r, http.StatusOK, snap, err)
	})
	mux.HandleFunc("GET /api/bouts/{id}/nso-snapshot", func(w http.ResponseWriter, r *http.Request) {
		token, ok := bearerToken(r)
		if !ok {
			writeError(w, r, ErrInvalidToken)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		snap, err := s.NSOSnapshot(r.Context(), token, r.PathValue("id"))
		respond(w, r, http.StatusOK, snap, err)
	})
	mux.HandleFunc("GET /api/bouts/{id}/coach-snapshot", func(w http.ResponseWriter, r *http.Request) {
		token, ok := bearerToken(r)
		if !ok {
			writeError(w, r, ErrInvalidToken)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		snap, err := s.CoachSnapshot(r.Context(), token, r.PathValue("id"))
		respond(w, r, http.StatusOK, snap, err)
	})
	mux.HandleFunc("PUT /api/bouts/{id}/coach-plan", func(w http.ResponseWriter, r *http.Request) {
		token, ok := bearerToken(r)
		if !ok {
			writeError(w, r, ErrInvalidToken)
			return
		}
		var in CoachPlanInput
		if !decode(w, r, &in) {
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		plan, err := s.SaveCoachPlan(r.Context(), token, r.PathValue("id"), in)
		respond(w, r, http.StatusOK, plan, err)
	})
	mux.HandleFunc("GET /api/bouts/{id}/events", func(w http.ResponseWriter, r *http.Request) {
		token, ok := bearerToken(r)
		if !ok {
			writeError(w, r, ErrInvalidToken)
			return
		}
		afterTs, err := strconv.ParseInt(r.URL.Query().Get("after_ts"), 10, 64)
		if err != nil || afterTs < 0 {
			writeJSON(w, r, http.StatusBadRequest, errorBody{Error: "INVALID_REQUEST", Message: "after_ts must be a non-negative integer"})
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		page, err := s.EventsAfter(r.Context(), token, r.PathValue("id"), afterTs)
		respond(w, r, http.StatusOK, page, err)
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
		if err == nil && result.Replayed {
			w.Header().Set("Idempotency-Replayed", "true")
		}
		respond(w, r, http.StatusOK, result, err)
	})

	mux.HandleFunc("POST /api/bouts/{id}/role-requests", func(w http.ResponseWriter, r *http.Request) {
		var req RoleRequest
		if decode(w, r, &req) {
			created, err := s.RequestRole(r.Context(), r.PathValue("id"), req)
			respond(w, r, http.StatusCreated, created, err)
		}
	})
	mux.HandleFunc("GET /api/bouts/{id}/role-requests/{rid}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		st, err := s.PollRoleRequest(r.Context(), r.PathValue("id"), r.PathValue("rid"), r.Header.Get(claimSecretHeader))
		status := http.StatusOK
		switch st.Status {
		case "pending":
			status = http.StatusAccepted
		case "revoked":
			status = http.StatusGone
		}
		respond(w, r, status, st, err)
	})
	mux.HandleFunc("GET /api/bouts/{id}/role-locks", hnso(func(w http.ResponseWriter, r *http.Request, sess Session) {
		w.Header().Set("Cache-Control", "no-store")
		v, err := s.RoleLocks(r.Context(), sess, r.PathValue("id"))
		respond(w, r, http.StatusOK, v, err)
	}))
	mux.HandleFunc("POST /api/bouts/{id}/role-locks/approve", hnso(func(w http.ResponseWriter, r *http.Request, sess Session) {
		var req struct {
			RequestID string `json:"request_id"`
		}
		if decode(w, r, &req) {
			v, err := s.ApproveRole(r.Context(), sess, r.PathValue("id"), req.RequestID)
			respond(w, r, http.StatusOK, v, err)
		}
	}))
	mux.HandleFunc("POST /api/bouts/{id}/role-locks/revoke", hnso(func(w http.ResponseWriter, r *http.Request, sess Session) {
		var req RevokeRequest
		if decode(w, r, &req) {
			err := s.RevokeRole(r.Context(), sess, r.PathValue("id"), req)
			respond(w, r, http.StatusOK, map[string]bool{"revoked": true}, err)
		}
	}))
	mux.HandleFunc("POST /api/bouts/{id}/hnso-token", hnso(func(w http.ResponseWriter, r *http.Request, sess Session) {
		g, err := s.HNSOToken(r.Context(), sess, r.PathValue("id"))
		respond(w, r, http.StatusOK, g, err)
	}))
	mux.HandleFunc("POST /api/bouts/{id}/rotate-pin", hnso(func(w http.ResponseWriter, r *http.Request, sess Session) {
		pin, err := s.RotatePIN(r.Context(), sess, r.PathValue("id"))
		respond(w, r, http.StatusOK, map[string]string{"join_pin": pin}, err)
	}))
	mux.HandleFunc("POST /api/bouts/{id}/finalize", hnso(func(w http.ResponseWriter, r *http.Request, sess Session) {
		d, err := s.FinalizeBout(r.Context(), sess, r.PathValue("id"))
		respond(w, r, http.StatusOK, d, err)
	}))
	mux.HandleFunc("POST /api/bouts/{id}/statsbook", hnso(func(w http.ResponseWriter, r *http.Request, sess Session) {
		st, err := s.RequestStatsbook(r.Context(), sess, r.PathValue("id"))
		respond(w, r, http.StatusAccepted, st, err)
	}))
	mux.HandleFunc("GET /api/bouts/{id}/statsbook", hnso(func(w http.ResponseWriter, r *http.Request, sess Session) {
		w.Header().Set("Cache-Control", "no-store")
		st, err := s.Statsbook(r.Context(), sess, r.PathValue("id"))
		respond(w, r, http.StatusOK, st, err)
	}))

	mux.HandleFunc("GET /api/sponsors", hnso(func(w http.ResponseWriter, r *http.Request, sess Session) {
		sps, err := s.Sponsors(r.Context(), sess)
		respond(w, r, http.StatusOK, map[string]any{"sponsors": sps}, err)
	}))
	mux.HandleFunc("POST /api/sponsors/upload-url", hnso(func(w http.ResponseWriter, r *http.Request, sess Session) {
		var req struct {
			ContentType   string `json:"content_type"`
			ContentLength int64  `json:"content_length"`
		}
		if decode(w, r, &req) {
			p, err := s.SponsorUploadURL(r.Context(), sess, req.ContentType, req.ContentLength)
			respond(w, r, http.StatusOK, p, err)
		}
	}))
	mux.HandleFunc("POST /api/sponsors", hnso(func(w http.ResponseWriter, r *http.Request, sess Session) {
		var in SponsorInput
		if decode(w, r, &in) {
			sp, err := s.UpsertSponsor(r.Context(), sess, in)
			respond(w, r, http.StatusOK, sp, err)
		}
	}))
	mux.HandleFunc("DELETE /api/sponsors/{id}", hnso(func(w http.ResponseWriter, r *http.Request, sess Session) {
		err := s.DeleteSponsor(r.Context(), sess, r.PathValue("id"))
		respond(w, r, http.StatusOK, map[string]bool{"deleted": true}, err)
	}))

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if cfg.OriginVerifySecret != "" &&
			subtle.ConstantTimeCompare([]byte(r.Header.Get(originVerifyHeader)), []byte(cfg.OriginVerifySecret)) != 1 {
			slog.WarnContext(r.Context(), "request bypassed the CDN origin header", "path", r.URL.Path)
			writeJSON(w, r, http.StatusForbidden, errorBody{Error: "FORBIDDEN"})
			return
		}
		mux.ServeHTTP(w, r)
	})
}

// sameOrigin requires a JSON body plus Sec-Fetch-Site: same-origin or an Origin equal to the site origin. Browsers send at
// least one of the two on every cross-site POST, and a cross-site form cannot set Content-Type: application/json.
func sameOrigin(r *http.Request, siteOrigin string) bool {
	if r.Method != http.MethodDelete || r.ContentLength > 0 {
		mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil || mt != "application/json" {
			return false
		}
	}
	if r.Header.Get("Sec-Fetch-Site") == "same-origin" {
		return true
	}
	origin := r.Header.Get("Origin")
	if origin == "" {
		return false
	}
	if siteOrigin != "" {
		return origin == siteOrigin
	}
	return origin == "https://"+r.Host || origin == "http://"+r.Host
}

func sameOriginOrReject(w http.ResponseWriter, r *http.Request, siteOrigin string) bool {
	if !sameOrigin(r, siteOrigin) {
		writeJSON(w, r, http.StatusForbidden, errorBody{Error: "CSRF_REJECTED", Message: "cookie mutations must be same-origin application/json"})
		return false
	}
	return true
}

func bearerToken(r *http.Request) (string, bool) {
	token, found := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !found || token == "" || strings.ContainsAny(token, " \t") {
		return "", false
	}
	return token, true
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
		writeJSON(w, r, http.StatusBadRequest, errorBody{Error: "INVALID_REQUEST", Message: msg})
		return false
	}
	return true
}

func writeError(w http.ResponseWriter, r *http.Request, err error) {
	var rejected *RejectedError
	status, code := http.StatusInternalServerError, "INTERNAL"
	switch {
	case errors.As(err, &rejected):
		status, code = http.StatusUnprocessableEntity, "RULE_REJECTED"
	case errors.Is(err, ErrDriftExceeded):
		status, code = http.StatusUnprocessableEntity, "DRIFT_EXCEEDED"
	case errors.Is(err, ErrPreconditionFailed):
		status, code = http.StatusConflict, "PRECONDITION_FAILED"
	case errors.Is(err, ErrStaleLease):
		status, code = http.StatusConflict, "LEASE_STALE"
	case errors.Is(err, ErrBoutFinal):
		status, code = http.StatusGone, "BOUT_FINAL"
	case errors.Is(err, ErrInvalidToken):
		status, code = http.StatusUnauthorized, "INVALID_TOKEN"
	case errors.Is(err, ErrInvalidCredentials), errors.Is(err, ErrNoSession):
		status, code = http.StatusUnauthorized, "UNAUTHORIZED"
	case errors.Is(err, ErrRoleNotPermitted):
		status, code = http.StatusForbidden, "ROLE_NOT_PERMITTED"
	case errors.Is(err, ErrInvalidJoinPIN):
		status, code = http.StatusForbidden, "INVALID_JOIN_PIN"
	case errors.Is(err, ErrRegistrationClosed):
		status, code = http.StatusForbidden, "REGISTRATION_CLOSED"
	case errors.Is(err, ErrEmailTaken):
		status, code = http.StatusConflict, "EMAIL_TAKEN"
	case errors.Is(err, ErrBoutNotOver), errors.Is(err, ErrBoutNotFinal), errors.Is(err, ErrRoleRequestRevoked):
		status, code = http.StatusConflict, "CONFLICT"
	case errors.Is(err, ErrTooManyRoleRequests), errors.Is(err, ErrTooManyOpenBouts):
		status, code = http.StatusTooManyRequests, "TOO_MANY_REQUESTS"
	case errors.Is(err, ErrIdempotencyKeyRequired):
		status, code = http.StatusBadRequest, "IDEMPOTENCY_KEY_REQUIRED"
	case errors.Is(err, ErrIdempotencyKeyReused):
		status, code = http.StatusUnprocessableEntity, "IDEMPOTENCY_KEY_REUSED"
	case errors.Is(err, ErrUnknownCommand), errors.Is(err, ErrInvalidCommand), errors.Is(err, ErrInvalidRoleRequest),
		errors.Is(err, ErrInvalidInput), errors.Is(err, ErrWeakPassword):
		status, code = http.StatusBadRequest, "INVALID_REQUEST"
	case errors.Is(err, ErrBoutNotFound), errors.Is(err, ErrRoleRequestNotFound), errors.Is(err, ErrNotFound):
		status, code = http.StatusNotFound, "NOT_FOUND"
	case errors.Is(err, ErrUnavailable):
		status, code = http.StatusServiceUnavailable, "UNAVAILABLE"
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
		status, body = http.StatusInternalServerError, []byte(`{"error":"INTERNAL"}`)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if _, err := w.Write(append(body, '\n')); err != nil {
		slog.DebugContext(r.Context(), "write response", "path", r.URL.Path, "error", err)
	}
}
