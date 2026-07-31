// Package fees is the plan: what a student is charged, and why.
//
// It answers "what does this child owe" as data, before any money has moved.
// Turning that into invoices and ledger postings is stage 4; nothing in this
// package writes to ledger_entries.
//
// The split matters because a school edits next year's fee structure in March,
// and that must not retroactively change what anyone has already been billed.
package fees

import (
	"time"

	"github.com/google/uuid"

	"github.com/school-erp/backend/internal/modules/ledger"
)

type Head struct {
	ID                uuid.UUID `json:"id"`
	Code              string    `json:"code"`
	Name              string    `json:"name"`
	IncomeAccountCode string    `json:"income_account_code"`
	IsRecurring       bool      `json:"is_recurring"`
	IsRefundable      bool      `json:"is_refundable"`
	IsActive          bool      `json:"is_active"`
	SortOrder         int       `json:"sort_order"`
}

type Term struct {
	ID         uuid.UUID `json:"id"`
	SessionID  uuid.UUID `json:"session_id"`
	Name       string    `json:"name"`
	Sequence   int       `json:"sequence"`
	DueDate    string    `json:"due_date"`
	GraceUntil *string   `json:"grace_until,omitempty"`
}

type Structure struct {
	ID          uuid.UUID  `json:"id"`
	BranchID    uuid.UUID  `json:"branch_id"`
	SessionID   uuid.UUID  `json:"session_id"`
	ClassID     *uuid.UUID `json:"class_id,omitempty"`
	ClassName   string     `json:"class_name,omitempty"`
	Name        string     `json:"name"`
	IsPublished bool       `json:"is_published"`
	IsActive    bool       `json:"is_active"`
	Items       []Item     `json:"items,omitempty"`
	// Total across every term, for the list view. A school picks a structure by
	// its annual figure, not by reading twenty rows.
	AnnualTotal ledger.Money `json:"annual_total"`
	CreatedAt   time.Time    `json:"created_at"`
}

type Item struct {
	ID        uuid.UUID    `json:"id"`
	FeeHeadID uuid.UUID    `json:"fee_head_id"`
	HeadCode  string       `json:"head_code"`
	HeadName  string       `json:"head_name"`
	TermID    uuid.UUID    `json:"term_id"`
	TermName  string       `json:"term_name"`
	Sequence  int          `json:"term_sequence"`
	Amount    ledger.Money `json:"amount"`
}

type Assignment struct {
	ID            uuid.UUID    `json:"id"`
	EnrollmentID  uuid.UUID    `json:"enrollment_id"`
	StudentID     uuid.UUID    `json:"student_id"`
	StudentName   string       `json:"student_name"`
	AdmissionNo   string       `json:"admission_no"`
	StructureID   uuid.UUID    `json:"structure_id"`
	StructureName string       `json:"structure_name"`
	AssignedOn    string       `json:"assigned_on"`
	Concessions   []Concession `json:"concessions,omitempty"`
}

type Concession struct {
	ID           uuid.UUID     `json:"id"`
	AssignmentID uuid.UUID     `json:"assignment_id"`
	FeeHeadID    *uuid.UUID    `json:"fee_head_id,omitempty"`
	HeadName     string        `json:"head_name,omitempty"`
	TermID       *uuid.UUID    `json:"term_id,omitempty"`
	TermName     string        `json:"term_name,omitempty"`
	Reason       string        `json:"reason"`
	Amount       *ledger.Money `json:"amount,omitempty"`
	// Percent is stored in hundredths of a percent internally so 12.5% is exact.
	Percent   *string   `json:"percent,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

// ─── the computed demand ─────────────────────────────────────────────────────

// DueLine is one head in one term, after concessions.
type DueLine struct {
	TermID     uuid.UUID    `json:"term_id"`
	TermName   string       `json:"term_name"`
	Sequence   int          `json:"term_sequence"`
	DueDate    string       `json:"due_date"`
	HeadID     uuid.UUID    `json:"fee_head_id"`
	HeadCode   string       `json:"head_code"`
	HeadName   string       `json:"head_name"`
	Gross      ledger.Money `json:"gross"`
	Concession ledger.Money `json:"concession"`
	Net        ledger.Money `json:"net"`
}

// TermDue groups the lines a parent actually sees: one instalment.
type TermDue struct {
	TermID     uuid.UUID    `json:"term_id"`
	TermName   string       `json:"term_name"`
	Sequence   int          `json:"term_sequence"`
	DueDate    string       `json:"due_date"`
	Lines      []DueLine    `json:"lines"`
	Gross      ledger.Money `json:"gross"`
	Concession ledger.Money `json:"concession"`
	Net        ledger.Money `json:"net"`
}

// Demand is the whole year for one student.
type Demand struct {
	EnrollmentID uuid.UUID    `json:"enrollment_id"`
	StudentID    uuid.UUID    `json:"student_id"`
	StudentName  string       `json:"student_name"`
	StructureID  uuid.UUID    `json:"structure_id"`
	Terms        []TermDue    `json:"terms"`
	Gross        ledger.Money `json:"gross"`
	Concession   ledger.Money `json:"concession"`
	Net          ledger.Money `json:"net"`
}

// ─── requests ────────────────────────────────────────────────────────────────

type HeadRequest struct {
	Code              string `json:"code"                binding:"required,min=2,max=32"`
	Name              string `json:"name"                binding:"required,min=2,max=100"`
	IncomeAccountCode string `json:"income_account_code"`
	IsRecurring       *bool  `json:"is_recurring"`
	IsRefundable      *bool  `json:"is_refundable"`
	SortOrder         int    `json:"sort_order"`
}

type TermRequest struct {
	SessionID  *uuid.UUID `json:"session_id"`
	Name       string     `json:"name"      binding:"required,min=1,max=50"`
	Sequence   int        `json:"sequence"  binding:"required,min=1"`
	DueDate    string     `json:"due_date"  binding:"required"`
	GraceUntil string     `json:"grace_until"`
}

type StructureRequest struct {
	BranchID  *uuid.UUID    `json:"branch_id"`
	SessionID *uuid.UUID    `json:"session_id"`
	ClassID   *uuid.UUID    `json:"class_id"`
	Name      string        `json:"name"  binding:"required,min=2,max=100"`
	Items     []ItemRequest `json:"items"`
}

type ItemRequest struct {
	FeeHeadID uuid.UUID    `json:"fee_head_id" binding:"required"`
	TermID    uuid.UUID    `json:"term_id"     binding:"required"`
	Amount    ledger.Money `json:"amount"`
}

// CopyStructureRequest clones an existing structure.
//
// Cross-school copying is not a feature that had to be prevented — it is
// unreachable by construction. Every request runs inside a transaction pinned to
// one school's schema, so `fee_structures` in another school is not merely
// forbidden, it is not visible to the query at all. The only thing this request
// can name is a branch of the same school.
//
// Copying to another SESSION is supported too, because "next year's fees are
// this year's plus ten percent" is the same operation. Terms are matched by
// sequence, since term ids differ per session but "Term 2" means Term 2.
type CopyStructureRequest struct {
	// Target branch. Omit to copy within the same branch (making a variant, e.g.
	// a Class IX RTE plan from the Class IX regular one).
	BranchID *uuid.UUID `json:"branch_id"`
	// Target session. Omit to stay in the source's session.
	SessionID *uuid.UUID `json:"session_id"`
	ClassID   *uuid.UUID `json:"class_id"`
	Name      string     `json:"name" binding:"required,min=2,max=100"`
	// Multiply every amount, in percent. 110 = a 10% increase, which is what a
	// school does every April. Omit or 100 for an exact copy.
	AdjustPercent *string `json:"adjust_percent"`
}

type AssignRequest struct {
	// Assign by enrolment when the caller has it, or by student when it does not
	// — the web app has a student id far more often.
	EnrollmentID *uuid.UUID `json:"enrollment_id"`
	StudentID    *uuid.UUID `json:"student_id"`
	StructureID  uuid.UUID  `json:"structure_id" binding:"required"`
}

// BulkAssignRequest puts a whole section on one structure, which is how a school
// actually does this: forty students at once, in March, not one at a time.
type BulkAssignRequest struct {
	SectionID   uuid.UUID `json:"section_id"   binding:"required"`
	StructureID uuid.UUID `json:"structure_id" binding:"required"`
	// Overwrite an existing assignment rather than skipping it. Off by default:
	// re-running an assignment must not silently move a child who was
	// deliberately put on a different plan.
	Replace bool `json:"replace"`
}

type BulkAssignResult struct {
	Assigned int `json:"assigned"`
	Skipped  int `json:"skipped"`
	Replaced int `json:"replaced"`
}

type ConcessionRequest struct {
	FeeHeadID *uuid.UUID    `json:"fee_head_id"`
	TermID    *uuid.UUID    `json:"term_id"`
	Reason    string        `json:"reason" binding:"required,min=3,max=200"`
	Amount    *ledger.Money `json:"amount"`
	Percent   *string       `json:"percent"`
}
