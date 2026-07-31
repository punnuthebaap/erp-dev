package fees

import (
	"time"

	"github.com/google/uuid"

	"github.com/school-erp/backend/internal/modules/ledger"
)

// Invoice is one term's demand, frozen.
//
// Everything a receipt needs to print is on the invoice and its lines rather
// than joined at read time: an invoice is a historical document, and a school
// renaming a fee head in November must not change what April's bill said.
type Invoice struct {
	ID           uuid.UUID `json:"id"`
	BranchID     uuid.UUID `json:"branch_id"`
	StudentID    uuid.UUID `json:"student_id"`
	StudentName  string    `json:"student_name,omitempty"`
	AdmissionNo  string    `json:"admission_no,omitempty"`
	SessionID    uuid.UUID `json:"session_id"`
	AssignmentID uuid.UUID `json:"assignment_id"`
	EnrollmentID uuid.UUID `json:"enrollment_id"`

	TermID   uuid.UUID `json:"term_id"`
	TermName string    `json:"term_name"`
	Sequence int       `json:"term_sequence"`

	IssueDate string `json:"issue_date"`
	DueDate   string `json:"due_date"`

	Gross      ledger.Money `json:"gross"`
	Concession ledger.Money `json:"concession"`
	Net        ledger.Money `json:"net"`
	// Paid and Outstanding come from fee_invoice_balances, which derives them
	// from the allocations rather than carrying a column that can drift.
	Paid        ledger.Money `json:"paid"`
	Outstanding ledger.Money `json:"outstanding"`

	Status           string        `json:"status"`
	CancelledReason  string        `json:"cancelled_reason,omitempty"`
	LedgerTxnID      *uuid.UUID    `json:"ledger_txn_id,omitempty"`
	Lines            []InvoiceLine `json:"lines,omitempty"`
	CreatedAt        time.Time     `json:"created_at"`
	IsOverdue        bool          `json:"is_overdue"`
	DaysPastDue      int           `json:"days_past_due,omitempty"`
	LateFeeEstimated ledger.Money  `json:"late_fee_estimated,omitempty"`
}

type InvoiceLine struct {
	ID          uuid.UUID    `json:"id"`
	FeeHeadID   uuid.UUID    `json:"fee_head_id"`
	HeadCode    string       `json:"head_code"`
	HeadName    string       `json:"head_name"`
	AccountCode string       `json:"account_code"`
	Gross       ledger.Money `json:"gross"`
	Concession  ledger.Money `json:"concession"`
	Net         ledger.Money `json:"net"`
}

// Payment is money received, and the receipt that proves it.
type Payment struct {
	ID           uuid.UUID  `json:"id"`
	BranchID     uuid.UUID  `json:"branch_id"`
	StudentID    uuid.UUID  `json:"student_id"`
	StudentName  string     `json:"student_name,omitempty"`
	AdmissionNo  string     `json:"admission_no,omitempty"`
	ClassName    string     `json:"class_name,omitempty"`
	SessionID    uuid.UUID  `json:"session_id"`
	EnrollmentID *uuid.UUID `json:"enrollment_id,omitempty"`

	ReceiptNo   string `json:"receipt_no"`
	ReceiptDate string `json:"receipt_date"`

	PaymentModeID uuid.UUID `json:"payment_mode_id"`
	ModeCode      string    `json:"mode_code"`
	ModeName      string    `json:"mode_name"`
	AccountCode   string    `json:"account_code"`

	Amount ledger.Money `json:"amount"`
	// Allocated is what settled invoices; Advance is the remainder, held as a
	// liability rather than quietly counted as income.
	Allocated ledger.Money `json:"allocated"`
	Advance   ledger.Money `json:"advance"`

	Reference string `json:"reference,omitempty"`
	Remarks   string `json:"remarks,omitempty"`

	Status          string     `json:"status"`
	CancelledReason string     `json:"cancelled_reason,omitempty"`
	CancelledAt     *time.Time `json:"cancelled_at,omitempty"`

	LedgerTxnID   *uuid.UUID `json:"ledger_txn_id,omitempty"`
	ReversalTxnID *uuid.UUID `json:"reversal_txn_id,omitempty"`

	Allocations []Allocation `json:"allocations,omitempty"`
	CreatedAt   time.Time    `json:"created_at"`
}

type Allocation struct {
	InvoiceID uuid.UUID    `json:"invoice_id"`
	TermName  string       `json:"term_name,omitempty"`
	Sequence  int          `json:"term_sequence,omitempty"`
	Amount    ledger.Money `json:"amount"`
}

// PassbookEntry is one line of a student's account: what was charged, what was
// paid, and what was left owing after it.
type PassbookEntry struct {
	Date        string       `json:"date"`
	Description string       `json:"description"`
	RefType     string       `json:"ref_type"`
	RefID       *uuid.UUID   `json:"ref_id,omitempty"`
	ReceiptNo   string       `json:"receipt_no,omitempty"`
	Charge      ledger.Money `json:"charge"`
	Credit      ledger.Money `json:"credit"`
	Balance     ledger.Money `json:"balance"`
}

type Passbook struct {
	StudentID   uuid.UUID       `json:"student_id"`
	StudentName string          `json:"student_name"`
	AdmissionNo string          `json:"admission_no"`
	Entries     []PassbookEntry `json:"entries"`
	TotalBilled ledger.Money    `json:"total_billed"`
	TotalPaid   ledger.Money    `json:"total_paid"`
	// Positive = the parent owes. Negative = the school is holding an advance.
	Balance ledger.Money `json:"balance"`
}

// LedgerAccount is what a student currently stands at, for the collection screen.
type StudentAccount struct {
	StudentID   uuid.UUID    `json:"student_id"`
	StudentName string       `json:"student_name"`
	AdmissionNo string       `json:"admission_no"`
	ClassName   string       `json:"class_name,omitempty"`
	BranchID    uuid.UUID    `json:"branch_id"`
	Invoices    []Invoice    `json:"invoices"`
	Payments    []Payment    `json:"payments"`
	Billed      ledger.Money `json:"billed"`
	Paid        ledger.Money `json:"paid"`
	Outstanding ledger.Money `json:"outstanding"`
	Advance     ledger.Money `json:"advance"`
	// The school's own policy, sent alongside so the collection form can be built
	// from data rather than from rules baked into the UI.
	AllowPartPayment bool `json:"allow_part_payment"`
	AllowOutOfOrder  bool `json:"allow_out_of_order"`
}

// ─── requests ────────────────────────────────────────────────────────────────

// GenerateInvoicesRequest raises one term's bills.
//
// Scope narrows from the whole branch down to one student, because all three are
// real: a school bills everybody in April, one section when a class is added
// late, and one child on the day they are admitted.
type GenerateInvoicesRequest struct {
	TermID    uuid.UUID  `json:"term_id" binding:"required"`
	BranchID  *uuid.UUID `json:"branch_id"`
	SectionID *uuid.UUID `json:"section_id"`
	ClassID   *uuid.UUID `json:"class_id"`
	StudentID *uuid.UUID `json:"student_id"`
	// Date the bill is dated. Defaults to today; a school catching up on last
	// month's billing wants the original date on the ledger.
	IssueDate string `json:"issue_date"`
	// Report what would be raised without writing anything. The fee office runs
	// this first every April, and so should we.
	DryRun bool `json:"dry_run"`
}

type GenerateResult struct {
	TermName string `json:"term_name"`
	Issued   int    `json:"issued"`
	// Already invoiced. Not an error: generation is idempotent by design, so a
	// second run over the same section is a no-op rather than a double bill.
	Skipped int `json:"skipped"`
	// Assigned to an unpublished structure. Refused individually rather than
	// failing the whole run, and named so the office can go and publish them.
	Unpublished  int          `json:"unpublished"`
	NoStructure  int          `json:"no_structure"`
	TotalBilled  ledger.Money `json:"total_billed"`
	DryRun       bool         `json:"dry_run"`
	Unpublishing []string     `json:"unpublished_structures,omitempty"`
}

// CollectRequest records a payment.
type CollectRequest struct {
	StudentID     uuid.UUID    `json:"student_id"     binding:"required"`
	PaymentModeID uuid.UUID    `json:"payment_mode_id" binding:"required"`
	Amount        ledger.Money `json:"amount"`
	ReceiptDate   string       `json:"receipt_date"`
	Reference     string       `json:"reference"`
	Remarks       string       `json:"remarks"`
	// Explicit allocation. Omit and the payment settles the oldest outstanding
	// invoices first, which is what a counter clerk means by "₹15,000 towards
	// fees" and what keeps a dues report meaningful.
	Allocations []AllocationRequest `json:"allocations"`
	// Set by the online-payment flow so a gateway redelivering a webhook credits
	// the money once. Ignored at the counter.
	IdempotencyKey string `json:"idempotency_key"`
}

type AllocationRequest struct {
	InvoiceID uuid.UUID    `json:"invoice_id" binding:"required"`
	Amount    ledger.Money `json:"amount"`
}

type CancelRequest struct {
	Reason string `json:"reason" binding:"required,min=3,max=200"`
}

// DuesFilter drives the outstanding register — the report a school actually runs.
type DuesFilter struct {
	SessionID *uuid.UUID
	BranchID  *uuid.UUID
	ClassID   *uuid.UUID
	SectionID *uuid.UUID
	TermID    *uuid.UUID
	// Only invoices past their due date.
	OverdueOnly bool
	Limit       int
	Offset      int
}

type DuesRow struct {
	StudentID   uuid.UUID    `json:"student_id"`
	StudentName string       `json:"student_name"`
	AdmissionNo string       `json:"admission_no"`
	ClassName   string       `json:"class_name,omitempty"`
	SectionName string       `json:"section_name,omitempty"`
	GuardianPh  string       `json:"guardian_phone,omitempty"`
	Billed      ledger.Money `json:"billed"`
	Paid        ledger.Money `json:"paid"`
	Outstanding ledger.Money `json:"outstanding"`
	OldestDue   string       `json:"oldest_due_date,omitempty"`
	DaysPastDue int          `json:"days_past_due,omitempty"`
}

type DuesReport struct {
	Rows        []DuesRow    `json:"rows"`
	Total       int          `json:"total"`
	Billed      ledger.Money `json:"billed"`
	Paid        ledger.Money `json:"paid"`
	Outstanding ledger.Money `json:"outstanding"`
}

// DayBook is the counter's end-of-day reconciliation: what came in, by mode.
type DayBook struct {
	Date     string        `json:"date"`
	BranchID uuid.UUID     `json:"branch_id"`
	Modes    []DayBookMode `json:"modes"`
	Payments []Payment     `json:"payments"`
	Total    ledger.Money  `json:"total"`
	Count    int           `json:"count"`
}

type DayBookMode struct {
	ModeCode string       `json:"mode_code"`
	ModeName string       `json:"mode_name"`
	Count    int          `json:"count"`
	Total    ledger.Money `json:"total"`
}
