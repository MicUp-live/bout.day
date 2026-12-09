package service

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"strings"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"

	"jamline/internal/store"
)

type WebAuthnRP struct {
	RPID        string
	Origin      string
	DisplayName string
}

type PasskeyView struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	AAGUID     string     `json:"aaguid"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
}

type PasskeyList struct {
	RPID     string        `json:"rp_id"`
	UserID   string        `json:"user_id"`
	Passkeys []PasskeyView `json:"passkeys"`
}

type webAuthnUser struct {
	user  store.User
	creds []webauthn.Credential
}

func (u webAuthnUser) WebAuthnID() []byte                         { return []byte(u.user.ID) }
func (u webAuthnUser) WebAuthnName() string                       { return u.user.Email }
func (u webAuthnUser) WebAuthnDisplayName() string                { return u.user.Email }
func (u webAuthnUser) WebAuthnCredentials() []webauthn.Credential { return u.creds }

func newWebAuthn(rp WebAuthnRP) (*webauthn.WebAuthn, error) {
	if rp.RPID == "" || rp.Origin == "" || net.ParseIP(rp.RPID) != nil {
		return nil, ErrInvalidInput
	}
	name := rp.DisplayName
	if name == "" {
		name = "bout.day"
	}
	return webauthn.New(&webauthn.Config{
		RPID:                              rp.RPID,
		RPDisplayName:                     name,
		RPOrigins:                         []string{rp.Origin},
		ExtensionsUnsolicitedOutputPolicy: protocol.UnsolicitedOutputPolicyIgnore,
	})
}

func decodeStoredCredentials(rows []store.UserPasskey) []webauthn.Credential {
	creds := make([]webauthn.Credential, 0, len(rows))
	for _, r := range rows {
		var c webauthn.Credential
		if err := json.Unmarshal([]byte(r.CredentialJSON), &c); err == nil {
			creds = append(creds, c)
		}
	}
	return creds
}

func formatAAGUID(raw []byte) string {
	if len(raw) != 16 {
		return "00000000-0000-0000-0000-000000000000"
	}
	return fmt.Sprintf("%x-%x-%x-%x-%x", raw[0:4], raw[4:6], raw[6:8], raw[8:10], raw[10:16])
}

func passkeyView(p store.UserPasskey) PasskeyView {
	name := p.Name
	if name == "" {
		name = "Passkey"
	}
	return PasskeyView{
		ID:         p.CredentialID,
		Name:       name,
		AAGUID:     p.AAGUID,
		CreatedAt:  p.CreatedAt,
		LastUsedAt: p.LastUsedAt,
	}
}

func (s *Service) ListPasskeys(ctx context.Context, sess Session, rpID string) (PasskeyList, error) {
	var rows []store.UserPasskey
	err := s.repo.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		if _, err := tx.UserByID(ctx, sess.UserID); err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return ErrNoSession
			}
			return err
		}
		var err error
		rows, err = tx.PasskeysByUser(ctx, sess.UserID)
		return err
	})
	if err != nil {
		return PasskeyList{}, err
	}
	out := make([]PasskeyView, 0, len(rows))
	for _, r := range rows {
		out = append(out, passkeyView(r))
	}
	return PasskeyList{
		RPID:     rpID,
		UserID:   base64.RawURLEncoding.EncodeToString([]byte(sess.UserID)),
		Passkeys: out,
	}, nil
}

func (s *Service) BeginPasskeyRegistration(ctx context.Context, sess Session, rp WebAuthnRP) (string, protocol.PublicKeyCredentialCreationOptions, error) {
	wa, err := newWebAuthn(rp)
	if err != nil {
		return "", protocol.PublicKeyCredentialCreationOptions{}, err
	}
	var u store.User
	var existing []store.UserPasskey
	err = s.repo.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		var err error
		u, err = tx.UserByID(ctx, sess.UserID)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return ErrNoSession
			}
			return err
		}
		existing, err = tx.PasskeysByUser(ctx, sess.UserID)
		return err
	})
	if err != nil {
		return "", protocol.PublicKeyCredentialCreationOptions{}, err
	}
	creds := decodeStoredCredentials(existing)
	exclude := make([]protocol.CredentialDescriptor, 0, len(creds))
	for _, c := range creds {
		exclude = append(exclude, c.Descriptor())
	}
	requireRK := true
	creation, sessionData, err := wa.BeginRegistration(
		webAuthnUser{user: u, creds: creds},
		webauthn.WithExclusions(exclude),
		webauthn.WithAuthenticatorSelection(protocol.AuthenticatorSelection{
			ResidentKey:        protocol.ResidentKeyRequirementRequired,
			RequireResidentKey: &requireRK,
			UserVerification:   protocol.VerificationPreferred,
		}),
	)
	if err != nil {
		return "", protocol.PublicKeyCredentialCreationOptions{}, err
	}
	rawSession, err := json.Marshal(sessionData)
	if err != nil {
		return "", protocol.PublicKeyCredentialCreationOptions{}, err
	}
	challengeID := "wac_" + randomHex(16)
	now := s.now().UTC()
	err = s.repo.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		return tx.InsertWebAuthnChallenge(ctx, store.WebAuthnChallenge{
			ChallengeID: challengeID,
			Purpose:     "register",
			UserID:      u.ID,
			SessionJSON: string(rawSession),
			ExpiresAt:   now.Add(webAuthnChallengeTTL),
		}, now)
	})
	if err != nil {
		return "", protocol.PublicKeyCredentialCreationOptions{}, err
	}
	return challengeID, creation.Response, nil
}

func (s *Service) FinishPasskeyRegistration(ctx context.Context, sess Session, rp WebAuthnRP, challengeID, name string, rawResponse []byte) (PasskeyView, error) {
	if challengeID == "" || len(rawResponse) == 0 {
		return PasskeyView{}, ErrInvalidChallenge
	}
	label := strings.TrimSpace(name)
	if len([]rune(label)) > 80 {
		return PasskeyView{}, ErrInvalidInput
	}
	if label == "" {
		label = "Passkey"
	}
	wa, err := newWebAuthn(rp)
	if err != nil {
		return PasskeyView{}, err
	}
	parsed, err := protocol.ParseCredentialCreationResponseBytes(rawResponse)
	if err != nil {
		return PasskeyView{}, ErrInvalidInput
	}
	now := s.now().UTC()
	var ch store.WebAuthnChallenge
	var u store.User
	var existing []store.UserPasskey
	err = s.repo.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		var err error
		ch, err = tx.ConsumeWebAuthnChallenge(ctx, challengeID, "register")
		if err != nil {
			return err
		}
		if ch.UserID != sess.UserID {
			return ErrInvalidChallenge
		}
		u, err = tx.UserByID(ctx, sess.UserID)
		if err != nil {
			return err
		}
		existing, err = tx.PasskeysByUser(ctx, sess.UserID)
		return err
	})
	if errors.Is(err, store.ErrNotFound) || (err == nil && !ch.ExpiresAt.After(now)) {
		return PasskeyView{}, ErrInvalidChallenge
	}
	if err != nil {
		return PasskeyView{}, err
	}
	var sessionData webauthn.SessionData
	if err := json.Unmarshal([]byte(ch.SessionJSON), &sessionData); err != nil {
		return PasskeyView{}, ErrInvalidChallenge
	}
	cred, err := wa.CreateCredential(webAuthnUser{user: u, creds: decodeStoredCredentials(existing)}, sessionData, parsed)
	if err != nil {
		return PasskeyView{}, ErrInvalidInput
	}
	credJSON, err := json.Marshal(cred)
	if err != nil {
		return PasskeyView{}, err
	}
	row := store.UserPasskey{
		CredentialID:   base64.RawURLEncoding.EncodeToString(cred.ID),
		UserID:         u.ID,
		Name:           label,
		AAGUID:         formatAAGUID(cred.Authenticator.AAGUID),
		CredentialJSON: string(credJSON),
		SignCount:      cred.Authenticator.SignCount,
		CreatedAt:      now,
	}
	err = s.repo.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		if _, err := tx.PasskeyByID(ctx, row.CredentialID); err == nil {
			return ErrInvalidInput
		} else if !errors.Is(err, store.ErrNotFound) {
			return err
		}
		return tx.InsertPasskey(ctx, row)
	})
	if err != nil {
		return PasskeyView{}, err
	}
	return passkeyView(row), nil
}

func (s *Service) BeginPasskeyLogin(ctx context.Context, rp WebAuthnRP) (string, protocol.PublicKeyCredentialRequestOptions, error) {
	wa, err := newWebAuthn(rp)
	if err != nil {
		return "", protocol.PublicKeyCredentialRequestOptions{}, err
	}
	assertion, sessionData, err := wa.BeginDiscoverableLogin(
		webauthn.WithUserVerification(protocol.VerificationPreferred),
	)
	if err != nil {
		return "", protocol.PublicKeyCredentialRequestOptions{}, err
	}
	rawSession, err := json.Marshal(sessionData)
	if err != nil {
		return "", protocol.PublicKeyCredentialRequestOptions{}, err
	}
	challengeID := "wac_" + randomHex(16)
	now := s.now().UTC()
	err = s.repo.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		return tx.InsertWebAuthnChallenge(ctx, store.WebAuthnChallenge{
			ChallengeID: challengeID,
			Purpose:     "login",
			SessionJSON: string(rawSession),
			ExpiresAt:   now.Add(webAuthnChallengeTTL),
		}, now)
	})
	if err != nil {
		return "", protocol.PublicKeyCredentialRequestOptions{}, err
	}
	return challengeID, assertion.Response, nil
}

func (s *Service) FinishPasskeyLogin(ctx context.Context, rp WebAuthnRP, challengeID string, rawResponse []byte) (User, error) {
	if challengeID == "" || len(rawResponse) == 0 {
		return User{}, ErrInvalidChallenge
	}
	wa, err := newWebAuthn(rp)
	if err != nil {
		return User{}, err
	}
	parsed, err := protocol.ParseCredentialRequestResponseBytes(rawResponse)
	if err != nil {
		return User{}, ErrInvalidInput
	}
	now := s.now().UTC()
	var ch store.WebAuthnChallenge
	err = s.repo.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		var err error
		ch, err = tx.ConsumeWebAuthnChallenge(ctx, challengeID, "login")
		return err
	})
	if errors.Is(err, store.ErrNotFound) || (err == nil && !ch.ExpiresAt.After(now)) {
		return User{}, ErrInvalidChallenge
	}
	if err != nil {
		return User{}, err
	}
	var sessionData webauthn.SessionData
	if err := json.Unmarshal([]byte(ch.SessionJSON), &sessionData); err != nil {
		return User{}, ErrInvalidChallenge
	}
	var foundUser store.User
	var credNotFound bool
	handler := func(rawID, userHandle []byte) (webauthn.User, error) {
		credID := base64.RawURLEncoding.EncodeToString(rawID)
		var pk store.UserPasskey
		var u store.User
		var all []store.UserPasskey
		err := s.repo.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
			var err error
			pk, err = tx.PasskeyByID(ctx, credID)
			if err != nil {
				return err
			}
			if len(userHandle) > 0 && string(userHandle) != pk.UserID {
				return store.ErrNotFound
			}
			u, err = tx.UserByID(ctx, pk.UserID)
			if err != nil {
				return err
			}
			all, err = tx.PasskeysByUser(ctx, u.ID)
			return err
		})
		if errors.Is(err, store.ErrNotFound) {
			credNotFound = true
			return nil, ErrPasskeyNotFound
		}
		if err != nil {
			return nil, err
		}
		foundUser = u
		return webAuthnUser{user: u, creds: decodeStoredCredentials(all)}, nil
	}
	_, cred, err := wa.ValidatePasskeyLogin(handler, sessionData, parsed)
	if credNotFound {
		return User{}, ErrPasskeyNotFound
	}
	if err != nil {
		return User{}, ErrInvalidCredentials
	}
	credJSON, err := json.Marshal(cred)
	if err != nil {
		return User{}, err
	}
	credID := base64.RawURLEncoding.EncodeToString(cred.ID)
	if cred.Authenticator.CloneWarning {
		slog.WarnContext(ctx, "passkey authenticator sign count regression detected", "user_id", foundUser.ID, "credential_id", credID)
	}
	if err := s.repo.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		return tx.UpdatePasskeyUsage(ctx, credID, string(credJSON), cred.Authenticator.SignCount, now)
	}); err != nil {
		return User{}, err
	}
	return User{ID: foundUser.ID, Username: foundUser.Email}, nil
}

func (s *Service) RenamePasskey(ctx context.Context, sess Session, credentialID, name string) error {
	name = strings.TrimSpace(name)
	if credentialID == "" || name == "" || len([]rune(name)) > 80 {
		return ErrInvalidInput
	}
	var updated bool
	err := s.repo.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		var err error
		updated, err = tx.RenamePasskey(ctx, sess.UserID, credentialID, name)
		return err
	})
	if err != nil {
		return err
	}
	if !updated {
		return ErrPasskeyNotFound
	}
	return nil
}

func (s *Service) DeletePasskey(ctx context.Context, sess Session, credentialID string) error {
	if credentialID == "" {
		return ErrInvalidInput
	}
	var deleted bool
	err := s.repo.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		var err error
		deleted, err = tx.DeletePasskey(ctx, sess.UserID, credentialID)
		return err
	})
	if err != nil {
		return err
	}
	if !deleted {
		return ErrPasskeyNotFound
	}
	return nil
}
