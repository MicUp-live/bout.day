package contracts

import (
	"testing"

	"jamline/internal/service"
)

// Story: login spends one Argon2id pass on an unknown username only if the precomputed hash literal really parses with
// the live parameters; a typo would make verifyPassword bail out instantly and reveal which usernames exist.
func TestLoginTimingEqualizerHashIsARealArgon2idHash(t *testing.T) {
	if !service.TimingEqualizerHashIsValid() {
		t.Fatal("the dummy password hash must carry the current Argon2id parameters, verify its plaintext, and reject any other password")
	}
}
