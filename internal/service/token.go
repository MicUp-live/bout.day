package service

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

var (
	ErrInvalidToken = errors.New("scoped role token is missing, malformed, expired, or issued for another bout")
	ErrWeakTokenKey = errors.New("token keys must be at least 32 bytes and not a repeated or low-variety pattern")
)

const (
	roleTokenTTL  = 12 * time.Hour
	tokenIssuer   = "jamline"
	tokenAudience = "jamline-nso"
	minTokenKey   = 32
	// Hex-encoded keys only use 16 distinct bytes, so the floor sits below that while still rejecting all-zero or ASCII-repeat keys.
	minDistinctKeyBytes = 8
)

// Claims bind a device to one role lease; a newer lease_epoch on the locked row fences every older token.
type Claims struct {
	Issuer       string `json:"iss"`
	Audience     string `json:"aud"`
	BoutID       string `json:"bout_id"`
	Role         string `json:"role"`
	DeviceID     string `json:"device_id"`
	RequestID    string `json:"request_id,omitempty"`
	OfficialName string `json:"official_name"`
	AuditHandle  string `json:"audit_handle,omitempty"`
	LeaseEpoch   int64  `json:"lease_epoch"`
	IssuedAt     int64  `json:"iat"`
	ExpiresAt    int64  `json:"exp"`
}

type signingKey struct {
	header string
	key    []byte
}

// tokenSigner signs with keys[0] and still verifies the retired keys behind it, so rotating TOKEN_KEY never logs out a live bout.
type tokenSigner struct {
	keys []signingKey
}

func validTokenKey(key []byte) bool {
	if len(key) < minTokenKey {
		return false
	}
	distinct := map[byte]bool{}
	for _, b := range key {
		distinct[b] = true
	}
	return len(distinct) >= minDistinctKeyBytes
}

func newTokenSigner(current []byte, previous ...[]byte) (tokenSigner, error) {
	var s tokenSigner
	for _, key := range append([][]byte{current}, previous...) {
		if !validTokenKey(key) {
			return tokenSigner{}, ErrWeakTokenKey
		}
		sum := sha256.Sum256(key)
		kid := hex.EncodeToString(sum[:8])
		header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"HS256","kid":"` + kid + `","typ":"JWT"}`))
		s.keys = append(s.keys, signingKey{header: header, key: key})
	}
	return s, nil
}

func (s tokenSigner) mint(c Claims) (string, error) {
	c.Issuer, c.Audience = tokenIssuer, tokenAudience
	body, err := json.Marshal(c)
	if err != nil {
		return "", err
	}
	k := s.keys[0]
	signingInput := k.header + "." + base64.RawURLEncoding.EncodeToString(body)
	return signingInput + "." + base64.RawURLEncoding.EncodeToString(mac(k.key, signingInput)), nil
}

func mac(key []byte, input string) []byte {
	h := hmac.New(sha256.New, key)
	h.Write([]byte(input))
	return h.Sum(nil)
}

// verify accepts only a header mint emits, matched byte for byte, so an attacker cannot downgrade to alg "none" or pick the key.
func (s tokenSigner) verify(token string, now time.Time, maxSkew time.Duration) (Claims, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return Claims{}, ErrInvalidToken
	}
	var key []byte
	for _, k := range s.keys {
		if subtle.ConstantTimeCompare([]byte(parts[0]), []byte(k.header)) == 1 {
			key = k.key
		}
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if key == nil || err != nil || !hmac.Equal(sig, mac(key, parts[0]+"."+parts[1])) {
		return Claims{}, ErrInvalidToken
	}
	body, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return Claims{}, ErrInvalidToken
	}
	var c Claims
	if err := json.Unmarshal(body, &c); err != nil || c.Issuer != tokenIssuer || c.Audience != tokenAudience ||
		c.BoutID == "" || c.Role == "" || c.DeviceID == "" || c.LeaseEpoch <= 0 {
		return Claims{}, ErrInvalidToken
	}
	nowS := now.Unix()
	if nowS >= c.ExpiresAt || c.IssuedAt > nowS+int64(maxSkew/time.Second) || c.ExpiresAt-c.IssuedAt > int64(roleTokenTTL/time.Second) {
		return Claims{}, ErrInvalidToken
	}
	return c, nil
}
