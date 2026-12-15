package service

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/argon2"

	"jamline/internal/store"
)

var (
	ErrInvalidCredentials      = errors.New("username or password is incorrect")
	ErrInvalidRecoveryCode     = errors.New("username or recovery code is incorrect")
	ErrUsernameTaken           = errors.New("an account already uses this username")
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
	SignedInCookie       = "signed_in"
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
// It is a literal so no binary pays for an Argon2id pass at start-up; it hashes equalizerInput with the parameters above.
const (
	equalizerInput = "jamline-timing-equalizer"
	dummyHash      = "$argon2id$v=19$m=19456,t=2,p=1$lREHAZaObYeURWxnJiAGAA$wsA1ecp35dcnGJkgSuQczfkRUbmdt5qy9lDPLGzwkiQ"
)

// TimingEqualizerHashIsValid reports whether dummyHash carries the current Argon2id parameters and verifies equalizerInput,
// so a typo in the literal cannot turn the login timing equalizer into an instant failure.
func TimingEqualizerHashIsValid() bool {
	prefix := fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$", argon2.Version, argonMemoryKiB, argonTime, argonThreads)
	return strings.HasPrefix(dummyHash, prefix) && verifyPassword(dummyHash, equalizerInput) && !verifyPassword(dummyHash, equalizerInput+"x")
}

type User struct {
	ID       string `json:"user_id"`
	Username string `json:"username"`
}

type Session struct {
	UserID    string
	ExpiresAt time.Time
}

// usernameRe accepts lowercase handles (and legacy email addresses so existing accounts keep signing in seamlessly).
var usernameRe = regexp.MustCompile(`^[a-z0-9._@+-]{3,254}$`)

func normalizeUsername(raw string) (string, bool) {
	u := strings.ToLower(strings.TrimSpace(raw))
	if !usernameRe.MatchString(u) {
		return "", false
	}
	return u, true
}

func (s *Service) Register(ctx context.Context, username, password string) (User, error) {
	if s.noRegister {
		return User{}, ErrRegistrationClosed
	}
	username, ok := normalizeUsername(username)
	if !ok {
		return User{}, ErrInvalidInput
	}
	if n := len([]rune(password)); n < minPassword || len(password) > maxPassword {
		return User{}, ErrWeakPassword
	}
	u := store.User{ID: "u_" + randomHex(12), Email: username, PasswordHash: hashPassword(password)}
	err := s.repo.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		if _, err := tx.UserByEmail(ctx, username); err == nil {
			return ErrUsernameTaken
		} else if !errors.Is(err, store.ErrNotFound) {
			return err
		}
		return tx.InsertUser(ctx, u)
	})
	if err != nil {
		return User{}, err
	}
	return User{ID: u.ID, Username: u.Email}, nil
}

func (s *Service) Login(ctx context.Context, username, password string) (User, error) {
	username, ok := normalizeUsername(username)
	if !ok || len(password) > maxPassword {
		verifyPassword(dummyHash, password)
		return User{}, ErrInvalidCredentials
	}
	var u store.User
	err := s.repo.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		var err error
		u, err = tx.UserByEmail(ctx, username)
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
	return User{ID: u.ID, Username: u.Email}, nil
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
	return User{ID: u.ID, Username: u.Email}, err
}

func (s *Service) ChangeUsername(ctx context.Context, sess Session, newUsername string) (User, error) {
	newUsername, ok := normalizeUsername(newUsername)
	if !ok {
		return User{}, ErrInvalidInput
	}
	var out User
	err := s.repo.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		u, err := tx.UserByID(ctx, sess.UserID)
		if errors.Is(err, store.ErrNotFound) {
			return ErrNoSession
		}
		if err != nil {
			return err
		}
		if u.Email == newUsername {
			out = User{ID: u.ID, Username: u.Email}
			return nil
		}
		if existing, err := tx.UserByEmail(ctx, newUsername); err == nil && existing.ID != sess.UserID {
			return ErrUsernameTaken
		} else if err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
		if err := tx.UpdateUsername(ctx, sess.UserID, newUsername); err != nil {
			return err
		}
		out = User{ID: u.ID, Username: newUsername}
		return nil
	})
	return out, err
}

func (s *Service) DeleteAccount(ctx context.Context, sess Session, confirmEmail string) error {
	if err := s.verifyAccountDeleteEmail(ctx, sess.UserID, confirmEmail); err != nil {
		return err
	}
	statsbookKeys, err := s.deleteOwnedBouts(ctx, sess.UserID)
	if err != nil {
		return err
	}
	if err := s.deleteOwnedTeams(ctx, sess.UserID); err != nil {
		return err
	}
	sponsorKeys, templateKey, err := s.deleteUserRecord(ctx, sess.UserID)
	if err != nil {
		return err
	}
	s.cleanupDeletedAccountObjects(ctx, sess.UserID, statsbookKeys, sponsorKeys, templateKey)
	return nil
}

func (s *Service) verifyAccountDeleteEmail(ctx context.Context, userID, confirmEmail string) error {
	var user store.User
	err := s.repo.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		var err error
		user, err = tx.UserByID(ctx, userID)
		return err
	})
	if errors.Is(err, store.ErrNotFound) {
		return ErrNoSession
	}
	if err != nil {
		return err
	}
	if strings.ToLower(strings.TrimSpace(confirmEmail)) != user.Email {
		return ErrInvalidInput
	}
	return nil
}

func (s *Service) deleteOwnedBouts(ctx context.Context, userID string) ([]string, error) {
	// Delete each owned bout in its own transaction so accounts with many bouts stay under DSQL's per-tx row cap.
	var statsbookKeys []string
	for {
		var bouts []store.Bout
		err := s.repo.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
			var err error
			bouts, err = tx.BoutsByOwner(ctx, userID)
			return err
		})
		if err != nil {
			return nil, err
		}
		if len(bouts) == 0 {
			return statsbookKeys, nil
		}
		for _, b := range bouts {
			key, err := s.deleteOwnedBout(ctx, userID, b.ID)
			if err != nil {
				return nil, err
			}
			if key != "" {
				statsbookKeys = append(statsbookKeys, key)
			}
		}
	}
}

func (s *Service) deleteOwnedBout(ctx context.Context, userID, boutID string) (string, error) {
	key, err := s.purgeBout(ctx, boutID, func(b store.Bout) bool { return b.OwnerID == userID })
	if errors.Is(err, store.ErrNotFound) {
		return "", nil
	}
	return key, err
}

const deleteTeamChunkSize = 5

func (s *Service) deleteOwnedTeams(ctx context.Context, userID string) error {
	// Delete teams in bounded batches so accounts near the 50-team cap stay under DSQL's 3,000-row tx limit.
	for {
		var teams []store.Team
		err := s.repo.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
			var err error
			teams, err = tx.TeamsByOwner(ctx, userID)
			return err
		})
		if err != nil {
			return err
		}
		if len(teams) == 0 {
			return nil
		}
		for i := 0; i < len(teams); i += deleteTeamChunkSize {
			end := min(i+deleteTeamChunkSize, len(teams))
			if err := s.deleteTeamChunk(ctx, userID, teams[i:end]); err != nil {
				return err
			}
		}
	}
}

func (s *Service) deleteTeamChunk(ctx context.Context, userID string, chunk []store.Team) error {
	return s.repo.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		for _, team := range chunk {
			if err := tx.DeleteTeam(ctx, userID, team.ID); err != nil && !errors.Is(err, store.ErrNotFound) {
				return err
			}
		}
		return nil
	})
}

func (s *Service) deleteUserRecord(ctx context.Context, userID string) ([]string, string, error) {
	var sponsorKeys []string
	var templateKey string
	err := s.repo.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		sponsorKeys = nil
		templateKey = ""
		sponsors, err := tx.SponsorsByOwner(ctx, userID)
		if err != nil {
			return err
		}
		for _, sp := range sponsors {
			if sp.AssetKey != "" {
				sponsorKeys = append(sponsorKeys, sp.AssetKey)
			}
		}
		k, err := tx.StatsbookTemplateKey(ctx, userID)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
		if err == nil {
			templateKey = k
		}
		return tx.DeleteUser(ctx, userID)
	})
	return sponsorKeys, templateKey, err
}

func (s *Service) cleanupDeletedAccountObjects(ctx context.Context, userID string, statsbookKeys, sponsorKeys []string, templateKey string) {
	if s.objects == nil {
		return
	}
	deleteObjectKeys(ctx, userID, "statsbook export", statsbookKeys, s.objects.DeleteStatsbookExport)
	deleteObjectKeys(ctx, userID, "sponsor asset", sponsorKeys, s.objects.DeleteSponsorAsset)
	if templateKey != "" {
		deleteObjectKeys(ctx, userID, "statsbook template", []string{templateKey}, s.objects.DeleteStatsbookTemplate)
	}
}

func deleteObjectKeys(ctx context.Context, userID, kind string, keys []string, del func(context.Context, string) error) {
	for _, key := range keys {
		if err := del(ctx, key); err != nil {
			slog.WarnContext(ctx, "delete "+kind+" failed after account delete", "user_id", userID, "key", key, "error", err)
		}
	}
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

// recoveryCandidate finds the account and confirms it still holds an unused code with this hash, in a read-only
// transaction, so a bogus request never pays for Argon2id and the hash never runs inside a database transaction.
func (s *Service) recoveryCandidate(ctx context.Context, username, codeHash string) (store.User, bool, error) {
	var u store.User
	found := false
	err := s.repo.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		found = false
		var err error
		u, err = tx.UserByEmail(ctx, username)
		if errors.Is(err, store.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		found, err = tx.HasRecoveryCode(ctx, u.ID, codeHash)
		return err
	})
	return u, found, err
}

// RecoverAccount checks the code first, hashes the new password outside any transaction, then burns the code and
// replaces the password atomically; losing a race to another use of the same code leaves the password untouched.
func (s *Service) RecoverAccount(ctx context.Context, username, recoveryCode, newPassword string) (User, error) {
	if err := validatePassword(newPassword); err != nil {
		return User{}, err
	}
	now := s.now()
	username, ok := normalizeUsername(username)
	limitKey := username
	if !ok {
		limitKey = "_invalid"
	}
	if s.recoverLimiter.isLocked(limitKey, now) {
		return User{}, ErrTooManyRecoveryAttempts
	}
	normCode := normalizeRecoveryCode(recoveryCode)
	if !ok || len(normCode) < 8 || len(normCode) > 32 {
		s.recoverLimiter.recordFailure(limitKey, now)
		return User{}, ErrInvalidRecoveryCode
	}
	codeHash := sha256Hex(normCode)
	u, valid, err := s.recoveryCandidate(ctx, username, codeHash)
	if err != nil {
		return User{}, err
	}
	if !valid {
		s.recoverLimiter.recordFailure(limitKey, now)
		return User{}, ErrInvalidRecoveryCode
	}
	newHash := hashPassword(newPassword)
	err = s.repo.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		consumed, err := tx.ConsumeRecoveryCode(ctx, u.ID, codeHash)
		if err != nil {
			return err
		}
		if !consumed {
			return ErrInvalidRecoveryCode
		}
		return tx.UpdateUserPassword(ctx, u.ID, newHash)
	})
	if errors.Is(err, ErrInvalidRecoveryCode) {
		s.recoverLimiter.recordFailure(limitKey, now)
		return User{}, ErrInvalidRecoveryCode
	}
	if err != nil {
		return User{}, err
	}
	s.recoverLimiter.clear(limitKey)
	return User{ID: u.ID, Username: u.Email}, nil
}
