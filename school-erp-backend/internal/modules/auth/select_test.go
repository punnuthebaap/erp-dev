package auth

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
)

var now = time.Date(2026, 7, 30, 12, 0, 0, 0, time.UTC)

// user builds a candidate. hash doubles as the "password" that verifies against
// it, so the tests read as "this account's password is X".
func user(hash, status string, lockedUntil *time.Time) *User {
	return &User{
		ID:           uuid.New(),
		Status:       status,
		PasswordHash: hash,
		LockedUntil:  lockedUntil,
	}
}

func verifier(password string) func(*User) bool {
	return func(u *User) bool { return u.PasswordHash == password }
}

func TestSelectLogin_SingleAccountHappyPath(t *testing.T) {
	u := user("correct", "active", nil)

	sel := selectLogin([]*User{u}, verifier("correct"), now)

	if sel.Err != nil {
		t.Fatalf("expected success, got %v", sel.Err)
	}
	if len(sel.Matched) != 1 || sel.Matched[0] != u {
		t.Fatalf("expected the one account to match, got %d", len(sel.Matched))
	}
}

func TestSelectLogin_WrongPasswordIsRecordedAgainstTheAccount(t *testing.T) {
	u := user("correct", "active", nil)

	sel := selectLogin([]*User{u}, verifier("wrong"), now)

	if !errors.Is(sel.Err, errNoMatch) {
		t.Fatalf("expected errNoMatch, got %v", sel.Err)
	}
	// The caller drives the lockout counter off Tried; if the account is missing
	// here, a wrong password never counts and the lockout silently stops working.
	if len(sel.Tried) != 1 {
		t.Fatalf("expected the attempt to be recorded, got %d", len(sel.Tried))
	}
}

// The pre-R3 precedence: a locked account reports as locked, not as a bad
// password, so the user stops guessing.
func TestSelectLogin_LockedAccountReportsLocked(t *testing.T) {
	until := now.Add(time.Hour)
	sel := selectLogin([]*User{user("correct", "active", &until)}, verifier("correct"), now)

	if !errors.Is(sel.Err, errLocked) {
		t.Fatalf("expected errLocked, got %v", sel.Err)
	}
	// A locked account must never reach bcrypt, or it becomes a way to make the
	// server burn CPU on demand.
	if len(sel.Tried) != 0 {
		t.Fatalf("locked account should not be tried, got %d", len(sel.Tried))
	}
}

func TestSelectLogin_ExpiredLockIsNotALock(t *testing.T) {
	past := now.Add(-time.Minute)
	sel := selectLogin([]*User{user("correct", "active", &past)}, verifier("correct"), now)

	if sel.Err != nil {
		t.Fatalf("expected an expired lock to be ignored, got %v", sel.Err)
	}
}

func TestSelectLogin_SuspendedAccountReportsSuspended(t *testing.T) {
	sel := selectLogin([]*User{user("correct", "suspended", nil)}, verifier("correct"), now)

	if !errors.Is(sel.Err, errSuspended) {
		t.Fatalf("expected errSuspended, got %v", sel.Err)
	}
}

// Regression: R3 provisions logins with status 'invited' and a generated
// one-time password. When only 'active' could sign in, every account the system
// created for itself was unusable — and reported as *suspended*, which sent the
// holder to the office instead of to the password field.
func TestSelectLogin_InvitedAccountCanSignIn(t *testing.T) {
	sel := selectLogin([]*User{user("one-time-pw", "invited", nil)}, verifier("one-time-pw"), now)

	if sel.Err != nil {
		t.Fatalf("an invited account must be able to sign in, got %v", sel.Err)
	}
	if len(sel.Matched) != 1 {
		t.Fatalf("expected the invited account to match, got %d", len(sel.Matched))
	}
}

func TestSelectLogin_OtherStatusesStillCannotSignIn(t *testing.T) {
	for _, status := range []string{"suspended", "deleted", "", "pending"} {
		sel := selectLogin([]*User{user("correct", status, nil)}, verifier("correct"), now)
		if !errors.Is(sel.Err, errSuspended) {
			t.Fatalf("status %q should not be able to sign in, got %v", status, sel.Err)
		}
	}
}

func TestSelectLogin_LockedBeatsSuspended(t *testing.T) {
	until := now.Add(time.Hour)
	sel := selectLogin([]*User{
		user("a", "suspended", nil),
		user("b", "active", &until),
	}, verifier("nothing"), now)

	if !errors.Is(sel.Err, errLocked) {
		t.Fatalf("expected errLocked to win, got %v", sel.Err)
	}
}

// Rule 2. A parent whose account at one school is locked must still be able to
// sign in to the other. If a locked sibling account short-circuits the attempt,
// one school locking a parent out locks them out of every school.
func TestSelectLogin_LockedSiblingDoesNotBlockAnotherSchool(t *testing.T) {
	until := now.Add(time.Hour)
	locked := user("shared", "active", &until)
	open := user("shared", "active", nil)

	sel := selectLogin([]*User{locked, open}, verifier("shared"), now)

	if sel.Err != nil {
		t.Fatalf("expected the unlocked account to log in, got %v", sel.Err)
	}
	if len(sel.Matched) != 1 || sel.Matched[0] != open {
		t.Fatalf("expected only the unlocked account to match")
	}
}

// Rule 3. Two schools, same password: ambiguous, and the caller must ask which.
func TestSelectLogin_SamePasswordAtTwoSchoolsIsAmbiguous(t *testing.T) {
	a := user("shared", "active", nil)
	b := user("shared", "active", nil)

	sel := selectLogin([]*User{a, b}, verifier("shared"), now)

	if sel.Err != nil {
		t.Fatalf("expected no error, got %v", sel.Err)
	}
	if len(sel.Matched) != 2 {
		t.Fatalf("expected both accounts to match, got %d", len(sel.Matched))
	}
}

// Different passwords at two schools is *not* ambiguous — the password already
// identified the school, and asking the user to pick one would be a regression
// for the case the whole feature exists to serve.
func TestSelectLogin_DifferentPasswordsAtTwoSchoolsResolveSilently(t *testing.T) {
	a := user("school-a-pw", "active", nil)
	b := user("school-b-pw", "active", nil)

	sel := selectLogin([]*User{a, b}, verifier("school-b-pw"), now)

	if sel.Err != nil {
		t.Fatalf("expected success, got %v", sel.Err)
	}
	if len(sel.Matched) != 1 || sel.Matched[0] != b {
		t.Fatalf("expected school B to be selected unambiguously")
	}
	// Both live accounts were tried, so a wrong password would count against both.
	if len(sel.Tried) != 2 {
		t.Fatalf("expected both live accounts to be tried, got %d", len(sel.Tried))
	}
}

func TestSelectLogin_NoCandidates(t *testing.T) {
	sel := selectLogin(nil, verifier("anything"), now)

	if !errors.Is(sel.Err, errNoMatch) {
		t.Fatalf("expected errNoMatch, got %v", sel.Err)
	}
	if len(sel.Tried) != 0 {
		t.Fatalf("expected nothing tried, got %d", len(sel.Tried))
	}
}

// A successful login must not record a failed attempt. Tried is populated on the
// happy path too, so the caller has to gate on Err — this pins that contract.
func TestSelectLogin_SuccessStillReportsWhatWasTried(t *testing.T) {
	u := user("correct", "active", nil)

	sel := selectLogin([]*User{u}, verifier("correct"), now)

	if sel.Err != nil {
		t.Fatalf("expected success, got %v", sel.Err)
	}
	if len(sel.Tried) != 1 {
		t.Fatalf("Tried should still list the account, got %d", len(sel.Tried))
	}
}
