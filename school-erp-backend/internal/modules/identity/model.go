// Package identity provisions logins for people the school has already created
// records for: admitted students, their guardians, and staff.
//
// It exists as its own module rather than as three private helpers because the
// work is identical in all three cases and genuinely awkward in all three: the
// login lives in control.users, which the tenant transaction that created the
// student cannot reach. See tenant/000009_login_provisioning.up.sql for why that
// forces a queue.
package identity

import (
	"time"

	"github.com/google/uuid"
)

// Subject kinds. These are the values of login_provisioning.subject_type.
const (
	SubjectStudent  = "student"
	SubjectGuardian = "guardian"
	SubjectStaff    = "staff"
)

const (
	StatusPending     = "pending"
	StatusProvisioned = "provisioned"
	StatusSkipped     = "skipped"
	StatusConflict    = "conflict"
)

// Request is one queued row: "this person should have a login".
type Request struct {
	ID          uuid.UUID
	SubjectType string
	SubjectID   uuid.UUID
	BranchID    uuid.UUID
	Status      string
	Attempts    int
}

// Subject is the person behind a Request, read from whichever tenant table the
// subject_type names. The three tables differ in column names (`name` vs
// `first_name`/`last_name`) but agree on everything that matters here.
type Subject struct {
	ID       uuid.UUID
	FullName string
	Email    string
	Phone    string
	BranchID uuid.UUID
	// RoleKey is fixed per subject type rather than chosen: a guardian gets
	// 'parent', a student 'student', a staff member 'teacher'. Anything finer —
	// an accountant, a librarian — is a deliberate change an admin makes on the
	// staff record, not something to guess from a job title string.
	RoleKey string
}

// Identifier is what the person will type on the sign-in form. Phone is
// preferred over email: Indian parents overwhelmingly have one and use it, and
// many have no email at all.
func (s Subject) Identifier() string {
	if s.Phone != "" {
		return s.Phone
	}
	return s.Email
}

// Result is one provisioning outcome, for logging and for the job's summary.
type Result struct {
	Request  Request
	Status   string
	Reason   string
	UserID   *uuid.UUID
	Password string // the generated one-time password, only when newly created
}

// Outcome aggregates a run for the log line.
type Outcome struct {
	Claimed     int
	Provisioned int
	Skipped     int
	Conflicts   int
	Failed      int
	StartedAt   time.Time
}
