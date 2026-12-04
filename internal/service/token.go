package service

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

var ErrInvalidToken = errors.New("scoped role token is missing, malformed, expired, or issued for another bout")

const roleTokenTTL = 12 * time.Hour

// Claims bind a device to one role lease; a newer lease_epoch on the locked row fences every older token.
type Claims struct {
	BoutID       string `json:"bout_id"`
	Role         string `json:"role"`
	DeviceID     string `json:"device_id"`
	OfficialName string `json:"official_name"`
	LeaseEpoch   int64  `json:"lease_epoch"`
	IssuedAt     int64  `json:"iat"`
	ExpiresAt    int64  `json:"exp"`
}

var tokenHeader = base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"HS256","typ":"JWT"}`))

type tokenSigner struct {
	key []byte
}

func (s tokenSigner) mint(c Claims) (string, error) {
	body, err := json.Marshal(c)
	if err != nil {
		return "", err
	}
	signingInput := tokenHeader + "." + base64.RawURLEncoding.EncodeToString(body)
	return signingInput + "." + s.sign(signingInput), nil
}

func (s tokenSigner) sign(input string) string {
	mac := hmac.New(sha256.New, s.key)
	mac.Write([]byte(input))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// verify accepts only the exact header mint emits so an attacker cannot downgrade to alg "none" or another algorithm.
func (s tokenSigner) verify(token string, now time.Time) (Claims, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 || subtle.ConstantTimeCompare([]byte(parts[0]), []byte(tokenHeader)) != 1 {
		return Claims{}, ErrInvalidToken
	}
	if !hmac.Equal([]byte(parts[2]), []byte(s.sign(parts[0]+"."+parts[1]))) {
		return Claims{}, ErrInvalidToken
	}
	body, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return Claims{}, ErrInvalidToken
	}
	var c Claims
	if err := json.Unmarshal(body, &c); err != nil || c.BoutID == "" || c.Role == "" || c.DeviceID == "" {
		return Claims{}, ErrInvalidToken
	}
	if now.Unix() >= c.ExpiresAt {
		return Claims{}, ErrInvalidToken
	}
	return c, nil
}
