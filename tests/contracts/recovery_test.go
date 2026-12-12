package contracts

import (
	"net/http"
	"sync"
	"testing"

	"jamline/internal/service"
)

type recoveryAccount struct {
	email string
	codes []string
}

func newRecoveryAccount(t *testing.T, b *backend) recoveryAccount {
	t.Helper()
	o := b.newOwner(t)
	var gen struct {
		Codes []string `json:"codes"`
	}
	o.into(o.post("/api/auth/recovery-codes/regenerate", map[string]any{}), &gen)
	return recoveryAccount{email: o.email, codes: gen.Codes}
}

func recoverWith(c *client, acct recoveryAccount, code, password string) response {
	return c.post("/api/auth/recover", map[string]string{
		"email": acct.email, "recovery_code": code, "new_password": password, "new_password_confirm": password,
	})
}

func canLogin(c *client, email, password string) bool {
	return c.post("/api/auth/login", map[string]string{"email": email, "password": password}).status == http.StatusOK
}

// Story: recovery proves the code first and only then replaces the password, burning the code exactly once.
func TestAccountRecoveryChecksTheCodeBeforeChangingAnything(t *testing.T) {
	b := newBackend(t)
	acct := newRecoveryAccount(t, b)

	if r := recoverWith(b.browser(t), acct, "AAAA-BBBB-CCCC", "never-applied-password-1"); r.status != http.StatusUnauthorized {
		t.Fatalf("a wrong code must 401, got %d %s", r.status, r.raw)
	}
	if !canLogin(b.browser(t), acct.email, ownerPassword) || canLogin(b.browser(t), acct.email, "never-applied-password-1") {
		t.Fatal("a rejected recovery must leave the password alone")
	}
	if n := b.count(t, `SELECT COUNT(*) FROM user_recovery_codes WHERE user_id = (SELECT user_id FROM users WHERE email = $1)`, acct.email); n != len(acct.codes) {
		t.Fatalf("a rejected recovery must burn no codes, %d left of %d", n, len(acct.codes))
	}

	if r := recoverWith(b.browser(t), acct, acct.codes[0], "recovered-password-one-1"); r.status != http.StatusOK {
		t.Fatalf("a valid code must recover the account, got %d %s", r.status, r.raw)
	}
	if !canLogin(b.browser(t), acct.email, "recovered-password-one-1") || canLogin(b.browser(t), acct.email, ownerPassword) {
		t.Fatal("recovery must replace the password")
	}

	if r := recoverWith(b.browser(t), acct, acct.codes[0], "replayed-password-two-2"); r.status != http.StatusUnauthorized {
		t.Fatalf("a replayed code must 401, got %d %s", r.status, r.raw)
	}
	if canLogin(b.browser(t), acct.email, "replayed-password-two-2") || !canLogin(b.browser(t), acct.email, "recovered-password-one-1") {
		t.Fatal("a replayed code must not change the password")
	}

	other := newRecoveryAccount(t, b)
	if r := recoverWith(b.browser(t), acct, other.codes[0], "borrowed-password-three-3"); r.status != http.StatusUnauthorized {
		t.Fatalf("another account's code must 401, got %d %s", r.status, r.raw)
	}
}

// Story: two devices race the same recovery code; exactly one wins and the loser's password is never stored.
func TestRacingRecoveriesOfOneCodeApplyOnlyTheWinner(t *testing.T) {
	b := newBackend(t)
	acct := newRecoveryAccount(t, b)
	passwords := []string{"racer-password-alpha-1", "racer-password-beta-22", "racer-password-gamma-3", "racer-password-delta-4"}
	var wg sync.WaitGroup
	var mu sync.Mutex
	winners := map[string]bool{}
	for _, pw := range passwords {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := b.svc.RecoverAccount(t.Context(), acct.email, acct.codes[0], pw)
			if err == nil {
				mu.Lock()
				winners[pw] = true
				mu.Unlock()
			} else if err != service.ErrInvalidRecoveryCode {
				t.Errorf("a losing racer must see the invalid-code error, got %v", err)
			}
		}()
	}
	wg.Wait()
	if len(winners) != 1 {
		t.Fatalf("exactly one racer may use the code, got %v", winners)
	}
	for _, pw := range passwords {
		if got := canLogin(b.browser(t), acct.email, pw); got != winners[pw] {
			t.Fatalf("password %q login=%v, winner=%v", pw, got, winners[pw])
		}
	}
}
