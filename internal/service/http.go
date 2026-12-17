package service

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"jamline/internal/logging"
)

type HandlerConfig struct {
	// OriginVerifySecret, when set, must arrive in X-Origin-Verify; CloudFront adds it, so direct execute-api calls are refused.
	OriginVerifySecret string
	// SiteOrigin is the browser origin (https://jamline.app) cookie mutations must come from. CloudFront does not forward
	// the viewer Host header, so the request's own Host cannot stand in for it in AWS; empty means compare against Host.
	SiteOrigin string
	// InsecureCookies omits the Secure attribute on session cookies for plain-HTTP local LAN operation (cmd/local).
	InsecureCookies           bool
	ValidateStatsbookTemplate func([]byte) error
}

const (
	maxBodyBytes       = 16 << 10
	originVerifyHeader = "X-Origin-Verify"
	claimSecretHeader  = "X-Claim-Secret"
	headerCacheControl = "Cache-Control"
	headerContentType  = "Content-Type"
	cacheNoStore       = "no-store"
	csrfRejectedMsg    = "cookie mutations must be same-origin application/json"
)

type errorBody struct {
	Error   string `json:"error"`
	Message string `json:"message,omitempty"`
	// RequestID on 500s lets a Head NSO's bug report point straight at the matching CloudWatch log line.
	RequestID string `json:"request_id,omitempty"`
}

type apiRouter struct {
	s   *Service
	cfg HandlerConfig
}

func (a apiRouter) session(w http.ResponseWriter, r *http.Request) (Session, bool) {
	c, err := r.Cookie(SessionCookie)
	if err != nil {
		writeJSON(w, r, http.StatusUnauthorized, errorBody{Error: "UNAUTHORIZED", Message: ErrNoSession.Error()})
		return Session{}, false
	}
	sess, err := a.s.VerifySession(c.Value)
	if err != nil {
		writeJSON(w, r, http.StatusUnauthorized, errorBody{Error: "UNAUTHORIZED", Message: ErrNoSession.Error()})
		return Session{}, false
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead && !sameOrigin(r, a.cfg.SiteOrigin) {
		writeJSON(w, r, http.StatusForbidden, errorBody{Error: "CSRF_REJECTED", Message: csrfRejectedMsg})
		return Session{}, false
	}
	return sess, true
}

func (a apiRouter) hnso(h func(w http.ResponseWriter, r *http.Request, sess Session)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if sess, ok := a.session(w, r); ok {
			h(w, r, sess)
		}
	}
}

func respond(w http.ResponseWriter, r *http.Request, status int, v any, err error) {
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, r, status, v)
}

func NewHandler(s *Service, cfg HandlerConfig) http.Handler {
	mux := http.NewServeMux()
	a := apiRouter{s: s, cfg: cfg}

	mux.HandleFunc("GET /api/time", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(headerCacheControl, cacheNoStore)
		writeJSON(w, r, http.StatusOK, map[string]int64{"server_now_ms": s.now().UnixMilli()})
	})

	a.registerAuthRoutes(mux)
	a.registerStatsbookTemplateRoutes(mux)
	a.registerKeybindingRoutes(mux)
	a.registerTeamRoutes(mux)
	a.registerBoutRoutes(mux)
	a.registerScoreAuditRoutes(mux)
	a.registerLiveRoutes(mux)
	a.registerRoleRoutes(mux)
	a.registerSponsorRoutes(mux)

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

func (a apiRouter) authed(w http.ResponseWriter, r *http.Request, u User, err error) {
	if err != nil {
		writeError(w, r, err)
		return
	}
	value, exp := a.s.MintSession(u.ID)
	http.SetCookie(w, &http.Cookie{
		Name: SessionCookie, Value: value, Path: "/", Expires: exp, MaxAge: int(sessionTTL.Seconds()),
		HttpOnly: true, Secure: !a.cfg.InsecureCookies, SameSite: http.SameSiteLaxMode,
	})
	http.SetCookie(w, &http.Cookie{
		Name: SignedInCookie, Value: "1", Path: "/", Expires: exp, MaxAge: int(sessionTTL.Seconds()),
		Secure: !a.cfg.InsecureCookies, SameSite: http.SameSiteLaxMode,
	})
	writeJSON(w, r, http.StatusOK, u)
}

func (a apiRouter) resolveRequestOrigin(r *http.Request) string {
	if a.cfg.SiteOrigin != "" {
		return a.cfg.SiteOrigin
	}
	if o := r.Header.Get("Origin"); o != "" {
		if parsed, err := url.Parse(o); err == nil && (parsed.Scheme == "http" || parsed.Scheme == "https") && parsed.Host == r.Host {
			return parsed.Scheme + "://" + parsed.Host
		}
	}
	scheme := "https"
	if a.cfg.InsecureCookies || r.TLS == nil {
		scheme = "http"
	}
	return scheme + "://" + r.Host
}

func (a apiRouter) webAuthnRP(r *http.Request) WebAuthnRP {
	u, err := url.Parse(a.resolveRequestOrigin(r))
	if err != nil || u.Host == "" {
		return WebAuthnRP{}
	}
	return WebAuthnRP{
		RPID:        u.Hostname(),
		Origin:      u.Scheme + "://" + u.Host,
		DisplayName: "bout.day",
	}
}

func (a apiRouter) setWebAuthnCookie(w http.ResponseWriter, challengeID string) {
	http.SetCookie(w, &http.Cookie{
		Name: WebAuthnCookie, Value: challengeID, Path: "/api/auth/passkeys",
		MaxAge: int(webAuthnChallengeTTL.Seconds()), HttpOnly: true,
		Secure: !a.cfg.InsecureCookies, SameSite: http.SameSiteLaxMode,
	})
}

func (a apiRouter) clearWebAuthnCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name: WebAuthnCookie, Value: "", Path: "/api/auth/passkeys",
		MaxAge: -1, HttpOnly: true, Secure: !a.cfg.InsecureCookies, SameSite: http.SameSiteLaxMode,
	})
}

func (a apiRouter) registerAuthRoutes(mux *http.ServeMux) {
	a.registerPasswordAndSessionRoutes(mux)
	a.registerRecoveryRoutes(mux)
	a.registerPasskeyManagementRoutes(mux)
	a.registerPasskeyLoginRoutes(mux)
}

func pickUserIdentifier(primary, fallback string) string {
	if primary != "" {
		return primary
	}
	return fallback
}

func (a apiRouter) clearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name: SessionCookie, Value: "", Path: "/", MaxAge: -1,
		HttpOnly: true, Secure: !a.cfg.InsecureCookies, SameSite: http.SameSiteLaxMode,
	})
	http.SetCookie(w, &http.Cookie{
		Name: SignedInCookie, Value: "", Path: "/", MaxAge: -1,
		Secure: !a.cfg.InsecureCookies, SameSite: http.SameSiteLaxMode,
	})
}

func (a apiRouter) registerPasswordAndSessionRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/auth/register", a.handleRegister)
	mux.HandleFunc("POST /api/auth/login", a.handleLogin)
	mux.HandleFunc("POST /api/auth/logout", a.handleLogout)
	mux.HandleFunc("GET /api/auth/me", a.hnso(a.handleMe))
	mux.HandleFunc("PUT /api/auth/username", a.hnso(a.handleChangeUsername))
	mux.HandleFunc("DELETE /api/auth/me", a.hnso(a.handleDeleteAccount))
	mux.HandleFunc("POST /api/auth/password", a.hnso(a.handleChangePassword))
}

type authCredentialsInput struct {
	Username        string `json:"username,omitempty"`
	Email           string `json:"email,omitempty"`
	Password        string `json:"password"`
	PasswordConfirm string `json:"password_confirm,omitempty"`
}

func (a apiRouter) handleRegister(w http.ResponseWriter, r *http.Request) {
	var c authCredentialsInput
	if !sameOriginOrReject(w, r, a.cfg.SiteOrigin) || !decode(w, r, &c) {
		return
	}
	if c.PasswordConfirm != "" && c.PasswordConfirm != c.Password {
		writeError(w, r, ErrPasswordMismatch)
		return
	}
	u, err := a.s.Register(r.Context(), pickUserIdentifier(c.Username, c.Email), c.Password)
	a.authed(w, r, u, err)
}

func (a apiRouter) handleLogin(w http.ResponseWriter, r *http.Request) {
	var c authCredentialsInput
	if !sameOriginOrReject(w, r, a.cfg.SiteOrigin) || !decode(w, r, &c) {
		return
	}
	u, err := a.s.Login(r.Context(), pickUserIdentifier(c.Username, c.Email), c.Password)
	a.authed(w, r, u, err)
}

func (a apiRouter) handleLogout(w http.ResponseWriter, r *http.Request) {
	if !sameOriginOrReject(w, r, a.cfg.SiteOrigin) {
		return
	}
	a.clearSessionCookie(w)
	writeJSON(w, r, http.StatusOK, map[string]bool{"signed_out": true})
}

func (a apiRouter) handleMe(w http.ResponseWriter, r *http.Request, sess Session) {
	w.Header().Set(headerCacheControl, cacheNoStore)
	u, err := a.s.Me(r.Context(), sess)
	respond(w, r, http.StatusOK, u, err)
}

func (a apiRouter) handleChangeUsername(w http.ResponseWriter, r *http.Request, sess Session) {
	w.Header().Set(headerCacheControl, cacheNoStore)
	var req struct {
		Username string `json:"username"`
	}
	if !decode(w, r, &req) {
		return
	}
	u, err := a.s.ChangeUsername(r.Context(), sess, req.Username)
	respond(w, r, http.StatusOK, u, err)
}

func (a apiRouter) handleDeleteAccount(w http.ResponseWriter, r *http.Request, sess Session) {
	w.Header().Set(headerCacheControl, cacheNoStore)
	var req struct {
		ConfirmUsername string `json:"confirm_username,omitempty"`
		ConfirmEmail    string `json:"confirm_email,omitempty"`
	}
	if !decode(w, r, &req) {
		return
	}
	if err := a.s.DeleteAccount(r.Context(), sess, pickUserIdentifier(req.ConfirmUsername, req.ConfirmEmail)); err != nil {
		writeError(w, r, err)
		return
	}
	a.clearSessionCookie(w)
	a.clearWebAuthnCookie(w)
	writeJSON(w, r, http.StatusOK, map[string]bool{"deleted": true})
}

func (a apiRouter) handleChangePassword(w http.ResponseWriter, r *http.Request, sess Session) {
	var req struct {
		CurrentPassword    string `json:"current_password"`
		NewPassword        string `json:"new_password"`
		NewPasswordConfirm string `json:"new_password_confirm,omitempty"`
	}
	if !decode(w, r, &req) {
		return
	}
	if req.NewPasswordConfirm != "" && req.NewPasswordConfirm != req.NewPassword {
		writeError(w, r, ErrPasswordMismatch)
		return
	}
	err := a.s.ChangePassword(r.Context(), sess, req.CurrentPassword, req.NewPassword)
	respond(w, r, http.StatusOK, map[string]bool{"updated": true}, err)
}

func (a apiRouter) registerRecoveryRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/auth/recovery-codes", a.hnso(func(w http.ResponseWriter, r *http.Request, sess Session) {
		w.Header().Set(headerCacheControl, cacheNoStore)
		n, err := a.s.RecoveryCodeCount(r.Context(), sess)
		respond(w, r, http.StatusOK, map[string]int{"remaining": n}, err)
	}))
	mux.HandleFunc("POST /api/auth/recovery-codes/regenerate", a.hnso(func(w http.ResponseWriter, r *http.Request, sess Session) {
		w.Header().Set(headerCacheControl, cacheNoStore)
		codes, err := a.s.RegenerateRecoveryCodes(r.Context(), sess)
		respond(w, r, http.StatusOK, map[string]any{"codes": codes, "remaining": len(codes)}, err)
	}))
	mux.HandleFunc("POST /api/auth/recover", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Username           string `json:"username,omitempty"`
			Email              string `json:"email,omitempty"`
			RecoveryCode       string `json:"recovery_code"`
			NewPassword        string `json:"new_password"`
			NewPasswordConfirm string `json:"new_password_confirm,omitempty"`
		}
		if !sameOriginOrReject(w, r, a.cfg.SiteOrigin) || !decode(w, r, &req) {
			return
		}
		if req.NewPasswordConfirm != "" && req.NewPasswordConfirm != req.NewPassword {
			writeError(w, r, ErrPasswordMismatch)
			return
		}
		ident := req.Username
		if ident == "" {
			ident = req.Email
		}
		u, err := a.s.RecoverAccount(r.Context(), ident, req.RecoveryCode, req.NewPassword)
		a.authed(w, r, u, err)
	})
}

func (a apiRouter) registerPasskeyManagementRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/auth/passkeys", a.hnso(func(w http.ResponseWriter, r *http.Request, sess Session) {
		w.Header().Set(headerCacheControl, cacheNoStore)
		list, err := a.s.ListPasskeys(r.Context(), sess, a.webAuthnRP(r).RPID)
		respond(w, r, http.StatusOK, list, err)
	}))
	mux.HandleFunc("POST /api/auth/passkeys/register/options", a.hnso(func(w http.ResponseWriter, r *http.Request, sess Session) {
		w.Header().Set(headerCacheControl, cacheNoStore)
		challengeID, opts, err := a.s.BeginPasskeyRegistration(r.Context(), sess, a.webAuthnRP(r))
		if err != nil {
			writeError(w, r, err)
			return
		}
		a.setWebAuthnCookie(w, challengeID)
		writeJSON(w, r, http.StatusOK, opts)
	}))
	mux.HandleFunc("POST /api/auth/passkeys/register/verify", a.hnso(func(w http.ResponseWriter, r *http.Request, sess Session) {
		w.Header().Set(headerCacheControl, cacheNoStore)
		c, err := r.Cookie(WebAuthnCookie)
		a.clearWebAuthnCookie(w)
		if err != nil || c.Value == "" {
			writeError(w, r, ErrInvalidChallenge)
			return
		}
		var req struct {
			Name       string          `json:"name,omitempty"`
			Credential json.RawMessage `json:"credential"`
		}
		if !decode(w, r, &req) {
			return
		}
		pk, err := a.s.FinishPasskeyRegistration(r.Context(), sess, a.webAuthnRP(r), c.Value, req.Name, req.Credential)
		respond(w, r, http.StatusCreated, pk, err)
	}))
	mux.HandleFunc("PUT /api/auth/passkeys/{id}", a.hnso(func(w http.ResponseWriter, r *http.Request, sess Session) {
		var req struct {
			Name string `json:"name"`
		}
		if !decode(w, r, &req) {
			return
		}
		err := a.s.RenamePasskey(r.Context(), sess, r.PathValue("id"), req.Name)
		respond(w, r, http.StatusOK, map[string]bool{"updated": true}, err)
	}))
	mux.HandleFunc("DELETE /api/auth/passkeys/{id}", a.hnso(func(w http.ResponseWriter, r *http.Request, sess Session) {
		err := a.s.DeletePasskey(r.Context(), sess, r.PathValue("id"))
		respond(w, r, http.StatusOK, map[string]bool{"deleted": true}, err)
	}))
}

func (a apiRouter) registerPasskeyLoginRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/auth/passkeys/login/options", func(w http.ResponseWriter, r *http.Request) {
		if !sameOriginOrReject(w, r, a.cfg.SiteOrigin) {
			return
		}
		w.Header().Set(headerCacheControl, cacheNoStore)
		challengeID, opts, err := a.s.BeginPasskeyLogin(r.Context(), a.webAuthnRP(r))
		if err != nil {
			writeError(w, r, err)
			return
		}
		a.setWebAuthnCookie(w, challengeID)
		writeJSON(w, r, http.StatusOK, opts)
	})
	mux.HandleFunc("POST /api/auth/passkeys/login/verify", func(w http.ResponseWriter, r *http.Request) {
		if !sameOriginOrReject(w, r, a.cfg.SiteOrigin) {
			return
		}
		w.Header().Set(headerCacheControl, cacheNoStore)
		c, err := r.Cookie(WebAuthnCookie)
		a.clearWebAuthnCookie(w)
		if err != nil || c.Value == "" {
			writeError(w, r, ErrInvalidChallenge)
			return
		}
		raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBodyBytes))
		if err != nil {
			writeError(w, r, ErrInvalidInput)
			return
		}
		u, err := a.s.FinishPasskeyLogin(r.Context(), a.webAuthnRP(r), c.Value, raw)
		a.authed(w, r, u, err)
	})
}

func (a apiRouter) registerTeamRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/teams", a.hnso(func(w http.ResponseWriter, r *http.Request, sess Session) {
		teams, err := a.s.Teams(r.Context(), sess)
		respond(w, r, http.StatusOK, map[string]any{"teams": teams}, err)
	}))
	mux.HandleFunc("POST /api/teams", a.hnso(func(w http.ResponseWriter, r *http.Request, sess Session) {
		var in TeamInput
		if decode(w, r, &in) {
			t, err := a.s.CreateTeam(r.Context(), sess, in)
			respond(w, r, http.StatusCreated, t, err)
		}
	}))
	mux.HandleFunc("PUT /api/teams/{id}", a.hnso(func(w http.ResponseWriter, r *http.Request, sess Session) {
		var in TeamInput
		if decode(w, r, &in) {
			t, err := a.s.UpdateTeam(r.Context(), sess, r.PathValue("id"), in)
			respond(w, r, http.StatusOK, t, err)
		}
	}))
	mux.HandleFunc("PUT /api/teams/{id}/roster", a.hnso(func(w http.ResponseWriter, r *http.Request, sess Session) {
		var in struct {
			Skaters []SkaterInput `json:"skaters"`
		}
		if decode(w, r, &in) {
			t, err := a.s.ReplaceRoster(r.Context(), sess, r.PathValue("id"), in.Skaters)
			respond(w, r, http.StatusOK, t, err)
		}
	}))
	mux.HandleFunc("DELETE /api/teams/{id}", a.hnso(func(w http.ResponseWriter, r *http.Request, sess Session) {
		err := a.s.DeleteTeam(r.Context(), sess, r.PathValue("id"))
		respond(w, r, http.StatusOK, map[string]bool{"deleted": true}, err)
	}))
}

func (a apiRouter) registerBoutRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/rulesets", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, r, http.StatusOK, rulesetPresets())
	})
	mux.HandleFunc("GET /api/bouts", a.hnso(func(w http.ResponseWriter, r *http.Request, sess Session) {
		bouts, err := a.s.Bouts(r.Context(), sess)
		respond(w, r, http.StatusOK, map[string]any{"bouts": bouts}, err)
	}))
	mux.HandleFunc("POST /api/bouts", a.hnso(func(w http.ResponseWriter, r *http.Request, sess Session) {
		var in BoutInput
		if decode(w, r, &in) {
			b, err := a.s.CreateBout(r.Context(), sess, in)
			respond(w, r, http.StatusCreated, b, err)
		}
	}))
	mux.HandleFunc("GET /api/bouts/{id}", a.hnso(func(w http.ResponseWriter, r *http.Request, sess Session) {
		w.Header().Set(headerCacheControl, cacheNoStore)
		b, err := a.s.Bout(r.Context(), sess, r.PathValue("id"))
		respond(w, r, http.StatusOK, b, err)
	}))
	mux.HandleFunc("PUT /api/bouts/{id}", a.hnso(func(w http.ResponseWriter, r *http.Request, sess Session) {
		var in BoutUpdateInput
		if decode(w, r, &in) {
			b, err := a.s.UpdateBout(r.Context(), sess, r.PathValue("id"), in)
			respond(w, r, http.StatusOK, b, err)
		}
	}))
	mux.HandleFunc("DELETE /api/bouts/{id}", a.hnso(func(w http.ResponseWriter, r *http.Request, sess Session) {
		err := a.s.DeleteBout(r.Context(), sess, r.PathValue("id"))
		respond(w, r, http.StatusOK, map[string]bool{"deleted": true}, err)
	}))
	mux.HandleFunc("PUT /api/bouts/{id}/sponsors", a.hnso(func(w http.ResponseWriter, r *http.Request, sess Session) {
		var in struct {
			SponsorIDs []string `json:"sponsor_ids"`
		}
		if decode(w, r, &in) {
			err := a.s.SetBoutSponsors(r.Context(), sess, r.PathValue("id"), in.SponsorIDs)
			respond(w, r, http.StatusOK, map[string]any{"sponsor_ids": uniqueIDs(in.SponsorIDs)}, err)
		}
	}))
	mux.HandleFunc("POST /api/bouts/{id}/finalize", a.hnso(func(w http.ResponseWriter, r *http.Request, sess Session) {
		var in struct {
			Force bool `json:"force"`
		}
		if r.ContentLength != 0 && !decode(w, r, &in) {
			return
		}
		d, err := a.s.finalizeBout(r.Context(), sess, r.PathValue("id"), in.Force)
		respond(w, r, http.StatusOK, d, err)
	}))
	mux.HandleFunc("POST /api/bouts/{id}/statsbook", a.hnso(func(w http.ResponseWriter, r *http.Request, sess Session) {
		st, err := a.s.RequestStatsbook(r.Context(), sess, r.PathValue("id"))
		respond(w, r, http.StatusAccepted, st, err)
	}))
	mux.HandleFunc("GET /api/bouts/{id}/statsbook", a.hnso(func(w http.ResponseWriter, r *http.Request, sess Session) {
		w.Header().Set(headerCacheControl, cacheNoStore)
		st, err := a.s.Statsbook(r.Context(), sess, r.PathValue("id"))
		respond(w, r, http.StatusOK, st, err)
	}))
	mux.HandleFunc("GET /api/bouts/{id}/co-hnsos", a.hnso(func(w http.ResponseWriter, r *http.Request, sess Session) {
		w.Header().Set(headerCacheControl, cacheNoStore)
		list, err := a.s.BoutCoHNSOs(r.Context(), sess, r.PathValue("id"))
		respond(w, r, http.StatusOK, map[string]any{"co_hnsos": list}, err)
	}))
	mux.HandleFunc("POST /api/bouts/{id}/co-hnsos", a.hnso(func(w http.ResponseWriter, r *http.Request, sess Session) {
		var in struct {
			Username string `json:"username,omitempty"`
			Email    string `json:"email,omitempty"`
		}
		if decode(w, r, &in) {
			ident := in.Username
			if ident == "" {
				ident = in.Email
			}
			c, err := a.s.AddBoutCoHNSO(r.Context(), sess, r.PathValue("id"), ident)
			respond(w, r, http.StatusCreated, c, err)
		}
	}))
	mux.HandleFunc("DELETE /api/bouts/{id}/co-hnsos/{user_id}", a.hnso(func(w http.ResponseWriter, r *http.Request, sess Session) {
		err := a.s.RemoveBoutCoHNSO(r.Context(), sess, r.PathValue("id"), r.PathValue("user_id"))
		respond(w, r, http.StatusOK, map[string]any{"removed": true}, err)
	}))
}

func bearerRoute(fn func(http.ResponseWriter, *http.Request, string)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token, ok := bearerTokenOrReject(w, r)
		if !ok {
			return
		}
		fn(w, r, token)
	}
}

func (a apiRouter) downloadAudit(w http.ResponseWriter, r *http.Request, token string) {
	w.Header().Set(headerCacheControl, cacheNoStore)
	format := r.URL.Query().Get("format")
	if format != "csv" && format != "json" {
		writeError(w, r, ErrInvalidInput)
		return
	}
	trail, err := a.s.exportAudit(r.Context(), token, r.PathValue("id"))
	if err != nil {
		writeError(w, r, err)
		return
	}
	w.Header().Set("Content-Disposition", `attachment; filename="bout-audit.`+format+`"`)
	if format == "json" {
		writeJSON(w, r, http.StatusOK, trail)
		return
	}
	data, err := trail.csvBytes()
	if err != nil {
		writeError(w, r, err)
		return
	}
	w.Header().Set(headerContentType, "text/csv; charset=utf-8")
	if _, err = w.Write(data); err != nil {
		slog.Error("write audit download", "error", err)
	}
}

func (a apiRouter) registerScoreAuditRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/bouts/{id}/audit/export", bearerRoute(a.downloadAudit))
	mux.HandleFunc("GET /api/bouts/{id}/audit", bearerRoute(func(w http.ResponseWriter, r *http.Request, token string) {
		w.Header().Set(headerCacheControl, cacheNoStore)
		page, err := a.s.boutActivity(r.Context(), token, r.PathValue("id"), r.URL.Query())
		respond(w, r, http.StatusOK, page, err)
	}))
	mux.HandleFunc("GET /api/bouts/{id}/score-audit", bearerRoute(func(w http.ResponseWriter, r *http.Request, token string) {
		w.Header().Set(headerCacheControl, cacheNoStore)
		audit, err := a.s.ScoreAudit(r.Context(), token, r.PathValue("id"))
		respond(w, r, http.StatusOK, audit, err)
	}))
	mux.HandleFunc("POST /api/bouts/{id}/score-audit/{eventID}/notes", bearerRoute(func(w http.ResponseWriter, r *http.Request, token string) {
		w.Header().Set(headerCacheControl, cacheNoStore)
		var in struct {
			Note string `json:"note"`
		}
		if !decode(w, r, &in) {
			return
		}
		note, replayed, err := a.s.AddScoreAuditNote(r.Context(), token, r.PathValue("id"), r.PathValue("eventID"), in.Note, r.Header.Get("Idempotency-Key"))
		if err == nil && replayed {
			w.Header().Set("Idempotency-Replayed", "true")
		}
		respond(w, r, http.StatusCreated, note, err)
	}))
}

func (a apiRouter) registerLiveRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/bouts/{code}/public-snapshot", func(w http.ResponseWriter, r *http.Request) {
		snap, err := a.s.PublicSnapshot(r.Context(), r.PathValue("code"))
		if err == nil {
			w.Header().Set(headerCacheControl, "public, max-age=2")
		}
		respond(w, r, http.StatusOK, snap, err)
	})
	mux.HandleFunc("GET /api/bouts/{id}/nso-snapshot", bearerRoute(func(w http.ResponseWriter, r *http.Request, token string) {
		w.Header().Set(headerCacheControl, cacheNoStore)
		snap, err := a.s.NSOSnapshot(r.Context(), token, r.PathValue("id"))
		respond(w, r, http.StatusOK, snap, err)
	}))
	mux.HandleFunc("GET /api/bouts/{id}/coach-snapshot", bearerRoute(func(w http.ResponseWriter, r *http.Request, token string) {
		w.Header().Set(headerCacheControl, cacheNoStore)
		snap, err := a.s.CoachSnapshot(r.Context(), token, r.PathValue("id"))
		respond(w, r, http.StatusOK, snap, err)
	}))
	mux.HandleFunc("PUT /api/bouts/{id}/coach-plan", bearerRoute(func(w http.ResponseWriter, r *http.Request, token string) {
		var in CoachPlanInput
		if !decode(w, r, &in) {
			return
		}
		w.Header().Set(headerCacheControl, cacheNoStore)
		plan, err := a.s.SaveCoachPlan(r.Context(), token, r.PathValue("id"), in)
		respond(w, r, http.StatusOK, plan, err)
	}))
	mux.HandleFunc("GET /api/bouts/{id}/events", bearerRoute(func(w http.ResponseWriter, r *http.Request, token string) {
		afterTs, err := strconv.ParseInt(r.URL.Query().Get("after_ts"), 10, 64)
		if err != nil || afterTs < 0 {
			writeJSON(w, r, http.StatusBadRequest, errorBody{Error: "INVALID_REQUEST", Message: "after_ts must be a non-negative integer"})
			return
		}
		w.Header().Set(headerCacheControl, cacheNoStore)
		page, err := a.s.EventsAfter(r.Context(), token, r.PathValue("id"), afterTs)
		respond(w, r, http.StatusOK, page, err)
	}))
	mux.HandleFunc("POST /api/bouts/{id}/commands", bearerRoute(func(w http.ResponseWriter, r *http.Request, token string) {
		var cmd struct {
			Command
			Recovery *clockRecovery `json:"clock_recovery,omitempty"`
		}
		if !decode(w, r, &cmd) {
			return
		}
		var result CommandResult
		var err error
		if cmd.Recovery != nil {
			result, err = a.s.recoverClock(r.Context(), token, r.PathValue("id"), *cmd.Recovery)
		} else {
			result, err = a.s.ApplyCommand(r.Context(), token, r.PathValue("id"), r.Header.Get("Idempotency-Key"), cmd.Command)
		}
		if err == nil && result.Replayed {
			w.Header().Set("Idempotency-Replayed", "true")
		}
		respond(w, r, http.StatusOK, result, err)
	}))
}

func (a apiRouter) registerRoleRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/bouts/{id}/role-requests", func(w http.ResponseWriter, r *http.Request) {
		var req RoleRequest
		if decode(w, r, &req) {
			created, err := a.s.RequestRole(r.Context(), r.PathValue("id"), req)
			respond(w, r, http.StatusCreated, created, err)
		}
	})
	mux.HandleFunc("GET /api/bouts/{id}/role-requests/{rid}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(headerCacheControl, cacheNoStore)
		st, err := a.s.PollRoleRequest(r.Context(), r.PathValue("id"), r.PathValue("rid"), r.Header.Get(claimSecretHeader))
		status := http.StatusOK
		switch st.Status {
		case "pending":
			status = http.StatusAccepted
		case "revoked":
			status = http.StatusGone
		}
		respond(w, r, status, st, err)
	})
	mux.HandleFunc("GET /api/bouts/{id}/role-locks", a.hnso(func(w http.ResponseWriter, r *http.Request, sess Session) {
		w.Header().Set(headerCacheControl, cacheNoStore)
		v, err := a.s.RoleLocks(r.Context(), sess, r.PathValue("id"))
		respond(w, r, http.StatusOK, v, err)
	}))
	mux.HandleFunc("POST /api/bouts/{id}/role-locks/approve", a.hnso(func(w http.ResponseWriter, r *http.Request, sess Session) {
		var req struct {
			RequestID string `json:"request_id"`
		}
		if decode(w, r, &req) {
			v, err := a.s.ApproveRole(r.Context(), sess, r.PathValue("id"), req.RequestID)
			respond(w, r, http.StatusOK, v, err)
		}
	}))
	mux.HandleFunc("POST /api/bouts/{id}/role-locks/revoke", a.hnso(func(w http.ResponseWriter, r *http.Request, sess Session) {
		var req RevokeRequest
		if decode(w, r, &req) {
			err := a.s.RevokeRole(r.Context(), sess, r.PathValue("id"), req)
			respond(w, r, http.StatusOK, map[string]bool{"revoked": true}, err)
		}
	}))
	mux.HandleFunc("POST /api/bouts/{id}/hnso-token", a.hnso(func(w http.ResponseWriter, r *http.Request, sess Session) {
		g, err := a.s.HNSOToken(r.Context(), sess, r.PathValue("id"))
		respond(w, r, http.StatusOK, g, err)
	}))
	mux.HandleFunc("POST /api/bouts/{id}/rotate-pin", a.hnso(func(w http.ResponseWriter, r *http.Request, sess Session) {
		pin, err := a.s.RotatePIN(r.Context(), sess, r.PathValue("id"))
		respond(w, r, http.StatusOK, map[string]string{"join_pin": pin}, err)
	}))
}

func (a apiRouter) registerSponsorRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/sponsors", a.hnso(func(w http.ResponseWriter, r *http.Request, sess Session) {
		sps, err := a.s.Sponsors(r.Context(), sess)
		respond(w, r, http.StatusOK, map[string]any{"sponsors": sps}, err)
	}))
	mux.HandleFunc("POST /api/sponsors/upload-url", a.hnso(func(w http.ResponseWriter, r *http.Request, sess Session) {
		var req struct {
			ContentType   string `json:"content_type"`
			ContentLength int64  `json:"content_length"`
		}
		if decode(w, r, &req) {
			p, err := a.s.SponsorUploadURL(r.Context(), sess, req.ContentType, req.ContentLength)
			respond(w, r, http.StatusOK, p, err)
		}
	}))
	mux.HandleFunc("POST /api/sponsors", a.hnso(func(w http.ResponseWriter, r *http.Request, sess Session) {
		var in SponsorInput
		if decode(w, r, &in) {
			sp, err := a.s.UpsertSponsor(r.Context(), sess, in)
			respond(w, r, http.StatusOK, sp, err)
		}
	}))
	mux.HandleFunc("DELETE /api/sponsors/{id}", a.hnso(func(w http.ResponseWriter, r *http.Request, sess Session) {
		err := a.s.DeleteSponsor(r.Context(), sess, r.PathValue("id"))
		respond(w, r, http.StatusOK, map[string]bool{"deleted": true}, err)
	}))
}

func bearerTokenOrReject(w http.ResponseWriter, r *http.Request) (string, bool) {
	token, ok := bearerToken(r)
	if !ok {
		writeError(w, r, ErrInvalidToken)
		return "", false
	}
	return token, true
}

// sameOrigin requires a JSON body plus Sec-Fetch-Site: same-origin or an Origin equal to the site origin. Browsers send at
// least one of the two on every cross-site POST, and a cross-site form cannot set Content-Type: application/json.
func sameOrigin(r *http.Request, siteOrigin string) bool {
	if r.Method != http.MethodDelete || r.ContentLength > 0 {
		mt, _, err := mime.ParseMediaType(r.Header.Get(headerContentType))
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
		writeJSON(w, r, http.StatusForbidden, errorBody{Error: "CSRF_REJECTED", Message: csrfRejectedMsg})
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
	return decodeLimited(w, r, v, maxBodyBytes, "body exceeds 16 KiB")
}

func decodeLimited(w http.ResponseWriter, r *http.Request, v any, limit int64, limitMessage string) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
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
			msg = limitMessage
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
	case errors.Is(err, ErrInvalidCredentials), errors.Is(err, ErrInvalidRecoveryCode), errors.Is(err, ErrNoSession):
		status, code = http.StatusUnauthorized, "UNAUTHORIZED"
	case errors.Is(err, ErrRoleNotPermitted):
		status, code = http.StatusForbidden, "ROLE_NOT_PERMITTED"
	case errors.Is(err, ErrInvalidJoinPIN):
		status, code = http.StatusForbidden, "INVALID_JOIN_PIN"
	case errors.Is(err, ErrRegistrationClosed):
		status, code = http.StatusForbidden, "REGISTRATION_CLOSED"
	case errors.Is(err, ErrUsernameTaken):
		status, code = http.StatusConflict, "USERNAME_TAKEN"
	case errors.Is(err, ErrStatsbookTemplateRequired):
		status, code = http.StatusConflict, "STATSBOOK_TEMPLATE_REQUIRED"
	case errors.Is(err, ErrStatsbookSubmission):
		status, code = http.StatusServiceUnavailable, "STATSBOOK_SUBMISSION_FAILED"
	case errors.Is(err, ErrBoutNotOver), errors.Is(err, ErrBoutNotFinal), errors.Is(err, ErrRoleRequestRevoked), errors.Is(err, ErrTeamInUse),
		errors.Is(err, ErrBoutStarted):
		status, code = http.StatusConflict, "CONFLICT"
	case errors.Is(err, ErrTooManyRoleRequests), errors.Is(err, ErrTooManyOpenBouts), errors.Is(err, ErrTooManyTeams),
		errors.Is(err, ErrTooManySponsors), errors.Is(err, ErrTooManySponsorUploads),
		errors.Is(err, ErrTooManyPINAttempts), errors.Is(err, ErrTooManyRecoveryAttempts):
		status, code = http.StatusTooManyRequests, "TOO_MANY_REQUESTS"
	case errors.Is(err, ErrIdempotencyKeyRequired):
		status, code = http.StatusBadRequest, "IDEMPOTENCY_KEY_REQUIRED"
	case errors.Is(err, ErrIdempotencyKeyReused):
		status, code = http.StatusUnprocessableEntity, "IDEMPOTENCY_KEY_REUSED"
	case errors.Is(err, ErrInvalidKeybindings):
		status, code = http.StatusBadRequest, "INVALID_KEYBINDINGS"
	case errors.Is(err, ErrUnknownCommand), errors.Is(err, ErrInvalidCommand), errors.Is(err, ErrInvalidRoleRequest),
		errors.Is(err, ErrInvalidInput), errors.Is(err, ErrWeakPassword), errors.Is(err, ErrPasswordMismatch), errors.Is(err, ErrInvalidChallenge):
		status, code = http.StatusBadRequest, "INVALID_REQUEST"
	case errors.Is(err, ErrBoutNotFound), errors.Is(err, ErrRoleRequestNotFound), errors.Is(err, ErrNotFound), errors.Is(err, ErrPasskeyNotFound):
		status, code = http.StatusNotFound, "NOT_FOUND"
	case errors.Is(err, ErrUnavailable):
		status, code = http.StatusServiceUnavailable, "UNAVAILABLE"
	}
	body := errorBody{Error: code}
	if status == http.StatusInternalServerError {
		slog.ErrorContext(r.Context(), "request failed", "method", r.Method, "path", r.URL.Path, "error", err)
		body.RequestID = logging.RequestID(r.Context())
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
	w.Header().Set(headerContentType, "application/json")
	w.WriteHeader(status)
	if _, err := w.Write(append(body, '\n')); err != nil {
		slog.DebugContext(r.Context(), "write response", "path", r.URL.Path, "error", err)
	}
}
