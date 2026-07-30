package auth

import (
	"errors"
	"time"
)

// errNoMatch means the candidates existed but none authenticated. The caller
// turns it into the generic bad-credentials response; it is a sentinel rather
// than that response directly so this file stays free of HTTP concerns.
var errNoMatch = errors.New("no candidate authenticated")

// canSignIn reports whether an account's status permits a login attempt.
//
// 'invited' is included, and that is not a loosening. R3 provisions logins for
// guardians and staff with a generated one-time password and status 'invited' —
// exactly the state the schema's CHECK constraint has always allowed for. When
// only 'active' could sign in, every account the system created for itself was
// unusable, and the holder was told their account was *suspended*, which is both
// wrong and alarming.
//
// The account still cannot do anything until the password is changed:
// must_change_password is set, and changing it promotes the row to 'active'.
func canSignIn(status string) bool {
	return status == "active" || status == "invited"
}

// Selection is the outcome of deciding which of several accounts a login is for.
type Selection struct {
	// Matched holds the accounts whose password verified. One is a normal login;
	// more than one means the caller must name a school.
	Matched []*User
	// Tried holds the accounts a password was actually checked against, which is
	// the set a failed attempt should be recorded against. Locked and suspended
	// accounts are never in here.
	Tried []*User
	// Err is errNoMatch, errLocked or errSuspended.
	Err error
}

// selectLogin decides which account an identifier + password refers to.
//
// It is pure — no database, no clock, no bcrypt — because it encodes three rules
// that are easy to get subtly wrong and expensive to get wrong at all:
//
//  1. Locked and suspended accounts are excluded *before* the password is
//     checked. This preserves the pre-R3 precedence (locked beats suspended
//     beats bad credentials) for the single-account case that is ~all logins,
//     and it stops a locked account being used to make the server run bcrypt.
//
//  2. "Locked" only wins when there is nothing else to try. A parent whose
//     account at school A is locked must still be able to sign in to school B,
//     so a locked sibling account cannot short-circuit the whole attempt.
//
//  3. Ambiguity is only ever reported after a password verifies. Reporting it
//     earlier would confirm that an identifier exists, and enumerate the schools
//     it exists at, to someone who has proved nothing.
//
// verify is injected so tests do not pay for bcrypt.
func selectLogin(candidates []*User, verify func(*User) bool, now time.Time) Selection {
	var (
		sel          Selection
		sawLocked    bool
		sawSuspended bool
	)

	for _, u := range candidates {
		switch {
		case u.LockedUntil != nil && u.LockedUntil.After(now):
			sawLocked = true
		case !canSignIn(u.Status):
			sawSuspended = true
		default:
			sel.Tried = append(sel.Tried, u)
		}
	}

	for _, u := range sel.Tried {
		if verify(u) {
			sel.Matched = append(sel.Matched, u)
		}
	}

	if len(sel.Matched) > 0 {
		return sel
	}

	// Nothing authenticated. If nothing was even tried, the reason is the state
	// of the accounts rather than the password, and that is worth saying — a
	// locked-out user who is told "wrong password" will keep guessing.
	if len(sel.Tried) == 0 {
		switch {
		case sawLocked:
			sel.Err = errLocked
		case sawSuspended:
			sel.Err = errSuspended
		default:
			sel.Err = errNoMatch
		}
		return sel
	}

	sel.Err = errNoMatch
	return sel
}
