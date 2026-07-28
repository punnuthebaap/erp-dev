package auth

import (
	"testing"
	"time"

	"github.com/school-erp/backend/pkg/password"
)

// The dummy hash exists to equalise login timing between "user not found" and
// "wrong password". A malformed hash makes Verify short-circuit on the parse,
// returning in microseconds and turning the endpoint back into a user-enumeration
// oracle. Asserting ErrMismatch alone would not catch that — a malformed hash
// returns ErrMismatch too — so we assert the argon2 work actually happened.
func TestDummyHashReachesArgon2(t *testing.T) {
	start := time.Now()
	err := password.Verify("anything", dummyHash)
	elapsed := time.Since(start)

	if err != password.ErrMismatch {
		t.Fatalf("dummy hash must parse and then mismatch, got %v", err)
	}
	// argon2id at m=19MiB, t=2 costs tens of milliseconds; a parse failure returns
	// in microseconds. 3ms separates the two by orders of magnitude.
	if elapsed < 3*time.Millisecond {
		t.Fatalf("Verify returned in %v — the dummy hash is malformed and short-circuited", elapsed)
	}
}
