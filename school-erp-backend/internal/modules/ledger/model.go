// Package ledger is the double-entry core every financial module posts through.
//
// Fee Collection, Online Payment, Income, Expense, Payroll, Money Map and
// Passbook are views over this one table rather than seven tables of their own.
// That is the whole design: build them separately and you get reports that
// disagree with each other and no way to tell which is right.
package ledger

import (
	"time"

	"github.com/google/uuid"
)

// System account codes. Go refers to accounts by code, never by name — a school
// may rename "Fee Receivable" to "Tuition Due" and posting must keep working.
const (
	AccCash            = "1000"
	AccBank            = "1010"
	AccFeeReceivable   = "1100"
	AccFeeInAdvance    = "2000"
	AccSecurityDeposit = "2100"
	AccOpeningEquity   = "3000"
	AccFeeIncome       = "4000"
	AccOtherIncome     = "4900"
	AccFeeConcession   = "5000"
	AccBankCharges     = "5100"
	AccOtherExpenses   = "5900"
)

// Reference types — what caused a posting.
const (
	RefFeeInvoice     = "fee_invoice"
	RefFeePayment     = "fee_payment"
	RefFeeConcession  = "fee_concession"
	RefOpeningBalance = "opening_balance"
	RefReversal       = "reversal"
)

type Account struct {
	ID            uuid.UUID `json:"id"`
	Code          string    `json:"code"`
	Name          string    `json:"name"`
	Type          string    `json:"type"`
	NormalBalance string    `json:"normal_balance"`
	IsSystem      bool      `json:"is_system"`
	IsActive      bool      `json:"is_active"`
}

// Signed returns an amount as it affects this account's balance: positive when
// it moves the account the way it normally goes, negative when it moves back.
//
// This lives here rather than in each report because getting it wrong inverts
// every figure the account appears in, and it is the sort of thing that gets
// re-derived slightly differently in the fourth place it is needed.
func (a Account) Signed(debit, credit Money) Money {
	if a.NormalBalance == "debit" {
		return debit - credit
	}
	return credit - debit
}

// Line is one side of a posting. Exactly one of Debit and Credit is non-zero;
// the database enforces this too.
type Line struct {
	AccountCode string     `json:"account_code"`
	Debit       Money      `json:"debit"`
	Credit      Money      `json:"credit"`
	StudentID   *uuid.UUID `json:"student_id,omitempty"`
	Narration   string     `json:"narration,omitempty"`
}

// Posting is a balanced set of lines, written as one transaction.
type Posting struct {
	BranchID  uuid.UUID  `json:"branch_id"`
	Date      time.Time  `json:"entry_date"`
	RefType   string     `json:"ref_type"`
	RefID     *uuid.UUID `json:"ref_id,omitempty"`
	Narration string     `json:"narration"`
	CreatedBy *uuid.UUID `json:"-"`
	Lines     []Line     `json:"lines"`
}

// Totals sums both sides.
func (p Posting) Totals() (debit, credit Money) {
	for _, l := range p.Lines {
		debit += l.Debit
		credit += l.Credit
	}
	return debit, credit
}

// Transaction is a posted header as read back.
type Transaction struct {
	ID         uuid.UUID  `json:"id"`
	BranchID   uuid.UUID  `json:"branch_id"`
	EntryDate  string     `json:"entry_date"`
	RefType    string     `json:"ref_type"`
	RefID      *uuid.UUID `json:"ref_id,omitempty"`
	Narration  string     `json:"narration"`
	ReversesID *uuid.UUID `json:"reverses_id,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	Entries    []Entry    `json:"entries,omitempty"`
}

type Entry struct {
	ID          uuid.UUID  `json:"id"`
	AccountID   uuid.UUID  `json:"account_id"`
	AccountCode string     `json:"account_code"`
	AccountName string     `json:"account_name"`
	Debit       Money      `json:"debit"`
	Credit      Money      `json:"credit"`
	StudentID   *uuid.UUID `json:"student_id,omitempty"`
	Narration   string     `json:"narration,omitempty"`
	EntryDate   string     `json:"entry_date"`
}
