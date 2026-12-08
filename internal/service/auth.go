package service

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"net/mail"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/argon2"

	"jamline/internal/store"
)

var (
	ErrInvalidCredentials      = errors.New("email or password is incorrect")
	ErrInvalidRecoveryCode     = errors.New("email or recovery code is incorrect")
	ErrEmailTaken              = errors.New("an account already uses this email")
	ErrWeakPassword            = errors.New("password must be 12 to 256 characters")
	ErrPasswordMismatch        = errors.New("passwords do not match")
	ErrRegistrationClosed      = errors.New("registration is closed on this deployment")
	ErrNoSession               = errors.New("sign in as the Head NSO first")
	ErrPasskeyNotFound         = errors.New("passkey not found")
	ErrInvalidChallenge        = errors.New("passkey challenge expired or invalid")
	ErrTooManyRecoveryAttempts = errors.New("too many recovery attempts; wait a few minutes and try again")
)

const (
	SessionCookie        = "jamline_session"
	WebAuthnCookie       = "jamline_webauthn"
	sessionTTL           = 24 * time.Hour
	webAuthnChallengeTTL = 5 * time.Minute
	minPassword          = 12
	maxPassword          = 256
	recoveryCodeCount    = 8
	recoveryCodeAlphabet = "23456789ABCDEFGHJKLMNPQRSTUVWXYZ"
)

// OWASP's Argon2id floor (19 MiB, 2 passes) keeps a login inside a 256 MB ARM64 Lambda's budget.
const (
	argonMemoryKiB = 19 * 1024
	argonTime      = 2
	argonThreads   = 1
	argonKeyLen    = 32
)

func hashPassword(password string) string {
	salt := make([]byte, 16)
	_, _ = rand.Read(salt)
	key := argon2.IDKey([]byte(password), salt, argonTime, argonMemoryKiB, argonThreads, argonKeyLen)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s", argon2.Version, argonMemoryKiB, argonTime, argonThreads,
		base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(key))
}

func verifyPassword(encoded, password string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[1] != "argon2id" || parts[2] != "v=19" {
		return false
	}
	var m uint32
	var t uint32
	var p uint8
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &m, &t, &p); err != nil || m == 0 || t == 0 || p == 0 || m > 256*1024 || t > 10 {
		return false
	}
	salt, err1 := base64.RawStdEncoding.DecodeString(parts[4])
	want, err2 := base64.RawStdEncoding.DecodeString(parts[5])
	if err1 != nil || err2 != nil || len(want) == 0 {
		return false
	}
	got := argon2.IDKey([]byte(password), salt, t, m, p, uint32(len(want)))
	return subtle.ConstantTimeCompare(got, want) == 1
}

// dummyHash makes an unknown email cost the same Argon2id pass as a wrong password, so login timing does not reveal accounts.
var dummyHash = hashPassword("jamline-timing-equalizer")

type User struct {
	ID    string `json:"user_id"`
	Email string `json:"email"`
}

type Session struct {
	UserID    string
	ExpiresAt time.Time
}

func normalizeEmail(email string) (string, bool) {
	email = strings.ToLower(strings.TrimSpace(email))
	addr, err := mail.ParseAddress(email)
	if err != nil || addr.Address != email || len(email) > 254 {
		return "", false
	}
	return email, true
}

func (s *Service) Register(ctx context.Context, email, password string) (User, error) {
	if s.noRegister {
		return User{}, ErrRegistrationClosed
	}
	email, ok := normalizeEmail(email)
	if !ok {
		return User{}, ErrInvalidInput
	}
	if n := len([]rune(password)); n < minPassword || len(password) > maxPassword {
		return User{}, ErrWeakPassword
	}
	u := store.User{ID: "u_" + randomHex(12), Email: email, PasswordHash: hashPassword(password)}
	err := s.repo.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		if _, err := tx.UserByEmail(ctx, email); err == nil {
			return ErrEmailTaken
		} else if !errors.Is(err, store.ErrNotFound) {
			return err
		}
		return tx.InsertUser(ctx, u)
	})
	if err != nil {
		return User{}, err
	}
	return User{ID: u.ID, Email: u.Email}, nil
}

func (s *Service) Login(ctx context.Context, email, password string) (User, error) {
	email, ok := normalizeEmail(email)
	if !ok || len(password) > maxPassword {
		verifyPassword(dummyHash, password)
		return User{}, ErrInvalidCredentials
	}
	var u store.User
	err := s.repo.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		var err error
		u, err = tx.UserByEmail(ctx, email)
		return err
	})
	if errors.Is(err, store.ErrNotFound) {
		verifyPassword(dummyHash, password)
		return User{}, ErrInvalidCredentials
	}
	if err != nil {
		return User{}, err
	}
	if !verifyPassword(u.PasswordHash, password) {
		return User{}, ErrInvalidCredentials
	}
	return User{ID: u.ID, Email: u.Email}, nil
}

func (s *Service) Me(ctx context.Context, sess Session) (User, error) {
	var u store.User
	err := s.repo.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		var err error
		u, err = tx.UserByID(ctx, sess.UserID)
		return err
	})
	if errors.Is(err, store.ErrNotFound) {
		return User{}, ErrNoSession
	}
	return User{ID: u.ID, Email: u.Email}, err
}

// MintSession returns the cookie value v1.<user_id>.<exp>.<mac>; the session is stateless, so logout clears the cookie and
// rotating the token key ends every session.
func (s *Service) MintSession(userID string) (string, time.Time) {
	exp := s.now().Add(sessionTTL).Truncate(time.Second)
	body := "v1." + userID + "." + strconv.FormatInt(exp.Unix(), 10)
	return body + "." + base64.RawURLEncoding.EncodeToString(mac(s.sessionKeys[0], body)), exp
}

func (s *Service) VerifySession(value string) (Session, error) {
	i := strings.LastIndexByte(value, '.')
	if i < 0 {
		return Session{}, ErrNoSession
	}
	body, sig := value[:i], value[i+1:]
	got, err := base64.RawURLEncoding.DecodeString(sig)
	if err != nil {
		return Session{}, ErrNoSession
	}
	valid := false
	for _, k := range s.sessionKeys {
		if hmac.Equal(got, mac(k, body)) {
			valid = true
		}
	}
	parts := strings.Split(body, ".")
	if !valid || len(parts) != 3 || parts[0] != "v1" || parts[1] == "" {
		return Session{}, ErrNoSession
	}
	exp, err := strconv.ParseInt(parts[2], 10, 64)
	if err != nil || s.now().Unix() >= exp {
		return Session{}, ErrNoSession
	}
	return Session{UserID: parts[1], ExpiresAt: time.Unix(exp, 0)}, nil
}

func validatePassword(password string) error {
	if n := len([]rune(password)); n < minPassword || len(password) > maxPassword {
		return ErrWeakPassword
	}
	return nil
}

func (s *Service) ChangePassword(ctx context.Context, sess Session, currentPassword, newPassword string) error {
	if err := validatePassword(newPassword); err != nil {
		return err
	}
	var u store.User
	err := s.repo.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		var err error
		u, err = tx.UserByID(ctx, sess.UserID)
		return err
	})
	if errors.Is(err, store.ErrNotFound) {
		return ErrNoSession
	}
	if err != nil {
		return err
	}
	if len(currentPassword) > maxPassword || !verifyPassword(u.PasswordHash, currentPassword) {
		return ErrInvalidCredentials
	}
	hash := hashPassword(newPassword)
	return s.repo.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		return tx.UpdateUserPassword(ctx, sess.UserID, hash)
	})
}

func generateRecoveryCode() string {
	var raw [12]byte
	_, _ = rand.Read(raw[:])
	var b strings.Builder
	b.Grow(14)
	for i, v := range raw {
		if i == 4 || i == 8 {
			b.WriteByte('-')
		}
		b.WriteByte(recoveryCodeAlphabet[int(v)%len(recoveryCodeAlphabet)])
	}
	return b.String()
}

func normalizeRecoveryCode(code string) string {
	var b strings.Builder
	for _, r := range strings.ToUpper(strings.TrimSpace(code)) {
		if r == '-' || r == ' ' {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

func (s *Service) RecoveryCodeCount(ctx context.Context, sess Session) (int, error) {
	var n int
	err := s.repo.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		var err error
		n, err = tx.CountRecoveryCodes(ctx, sess.UserID)
		return err
	})
	return n, err
}

func (s *Service) RegenerateRecoveryCodes(ctx context.Context, sess Session) ([]string, error) {
	codes := make([]string, recoveryCodeCount)
	hashes := make([]string, recoveryCodeCount)
	for i := range codes {
		codes[i] = generateRecoveryCode()
		hashes[i] = sha256Hex(normalizeRecoveryCode(codes[i]))
	}
	now := s.now().UTC()
	err := s.repo.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		if _, err := tx.UserByID(ctx, sess.UserID); err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return ErrNoSession
			}
			return err
		}
		return tx.ReplaceRecoveryCodes(ctx, sess.UserID, hashes, now)
	})
	if err != nil {
		return nil, err
	}
	return codes, nil
}

func (s *Service) RecoverAccount(ctx context.Context, email, recoveryCode, newPassword string) (User, error) {
	if err := validatePassword(newPassword); err != nil {
		return User{}, err
	}
	now := s.now()
	email, ok := normalizeEmail(email)
	limitKey := email
	if !ok {
		limitKey = "_invalid"
	}
	if s.recoverLimiter.isLocked(limitKey, now) {
		return User{}, ErrTooManyRecoveryAttempts
	}
	normCode := normalizeRecoveryCode(recoveryCode)
	if !ok || len(normCode) < 8 || len(normCode) > 32 {
		s.recoverLimiter.recordFailure(limitKey, now)
		verifyPassword(dummyHash, newPassword)
		return User{}, ErrInvalidRecoveryCode
	}
	codeHash := sha256Hex(normCode)
	newHash := hashPassword(newPassword)
	var u store.User
	err := s.repo.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		var err error
		u, err = tx.UserByEmail(ctx, email)
		if err != nil {
			return err
		}
		ok, err := tx.ConsumeRecoveryCode(ctx, u.ID, codeHash)
		if err != nil {
			return err
		}
		if !ok {
			return ErrInvalidRecoveryCode
		}
		return tx.UpdateUserPassword(ctx, u.ID, newHash)
	})
	if errors.Is(err, store.ErrNotFound) || errors.Is(err, ErrInvalidRecoveryCode) {
		s.recoverLimiter.recordFailure(limitKey, now)
		return User{}, ErrInvalidRecoveryCode
	}
	if err != nil {
		return User{}, err
	}
	s.recoverLimiter.clear(limitKey)
	return User{ID: u.ID, Email: u.Email}, nil
}
