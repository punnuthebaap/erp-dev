package fees

import (
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/google/uuid"

	"github.com/school-erp/backend/internal/modules/ledger"
)

// This file is the arithmetic of collection, with no database and no clock.
//
// It is separated for the same reason ComputeDemand is: these are the rules a
// parent checks against their own receipt, and an auditor checks against the
// books. They should be provable without a Postgres instance.

// ─── receipt numbers ─────────────────────────────────────────────────────────

// ReceiptTokens are the substitutions a school's receipt_format may use.
type ReceiptTokens struct {
	Prefix  string
	Session string
	Branch  string
	Seq     int64
	Pad     int
}

// FormatReceiptNo renders a receipt number from the branch's configured format.
//
// The format is a string a school edits — 'RCP/{SESSION}/{SEQ}',
// '{BRANCH}-{SEQ}', 'DPS/RNC/{SESSION}/{SEQ}' — rather than a switch over three
// hard-coded styles, because the fourth school always wants a fourth style.
//
// An unknown token is left alone rather than blanked: a school that types
// {YEAR} should see {YEAR} in the preview and fix it, not silently get a
// receipt number with a hole in it.
func FormatReceiptNo(format string, t ReceiptTokens) string {
	if t.Pad < 1 {
		t.Pad = 1
	}
	if t.Pad > 12 {
		t.Pad = 12
	}
	seq := fmt.Sprintf("%0*d", t.Pad, t.Seq)

	r := strings.NewReplacer(
		"{PREFIX}", t.Prefix,
		"{SESSION}", t.Session,
		"{BRANCH}", t.Branch,
		"{SEQ}", seq,
	)
	return r.Replace(format)
}

// ─── allocation ──────────────────────────────────────────────────────────────

// Outstanding is one unpaid invoice, as allocation sees it.
type Outstanding struct {
	InvoiceID uuid.UUID
	Sequence  int
	DueDate   string
	TermName  string
	Balance   ledger.Money
}

// Policy is the branch's collection rules. Both fields are things schools
// genuinely disagree about, so neither is a constant.
type Policy struct {
	AllowPartPayment bool
	AllowOutOfOrder  bool
}

var (
	ErrNothingToPay = errors.New("this student has no outstanding invoices")
	ErrOverPayment  = errors.New("allocations exceed the amount being paid")
	ErrPartPayment  = errors.New("part payment is not allowed: pay the instalment in full")
	ErrOutOfOrder   = errors.New("an earlier instalment is still outstanding")
	ErrOverAllocate = errors.New("an allocation is more than the invoice is for")
	ErrUnknownDue   = errors.New("that invoice is not outstanding for this student")
)

// AutoAllocate settles the oldest instalments first.
//
// Oldest-first is not a preference, it is the only rule that keeps a dues report
// meaningful: if ₹15,000 could land on Term 3 while Term 1 sits unpaid, "who is
// behind on fees" stops being answerable. A school that genuinely wants
// otherwise sets allow_out_of_order and allocates explicitly.
//
// Anything left over after every invoice is cleared is an advance — returned
// separately so the caller can post it to a liability account instead of
// pretending it was earned.
func AutoAllocate(amount ledger.Money, dues []Outstanding) (parts []Allocation, advance ledger.Money) {
	ordered := make([]Outstanding, len(dues))
	copy(ordered, dues)
	sortDues(ordered)

	left := amount
	for _, d := range ordered {
		if left <= 0 {
			break
		}
		if d.Balance <= 0 {
			continue
		}
		take := d.Balance
		if take > left {
			take = left
		}
		parts = append(parts, Allocation{
			InvoiceID: d.InvoiceID,
			TermName:  d.TermName,
			Sequence:  d.Sequence,
			Amount:    take,
		})
		left -= take
	}
	return parts, left
}

// ValidateAllocations checks a caller-supplied split against the school's policy.
//
// Explicit allocation exists because a parent sometimes says "this is for the
// bus, not the tuition" and the clerk must be able to honour that. It is still
// bounded by the same two policy switches — otherwise the policy would apply to
// the easy path and be bypassable on the hard one.
func ValidateAllocations(amount ledger.Money, requested []AllocationRequest,
	dues []Outstanding, p Policy) (parts []Allocation, advance ledger.Money, err error) {

	byID := make(map[uuid.UUID]Outstanding, len(dues))
	for _, d := range dues {
		byID[d.InvoiceID] = d
	}

	ordered := make([]Outstanding, len(dues))
	copy(ordered, dues)
	sortDues(ordered)

	var total ledger.Money
	settled := make(map[uuid.UUID]ledger.Money, len(requested))

	for _, r := range requested {
		if !r.Amount.IsPositive() {
			return nil, 0, fmt.Errorf("an allocation must be more than zero")
		}
		d, ok := byID[r.InvoiceID]
		if !ok {
			return nil, 0, ErrUnknownDue
		}
		if settled[r.InvoiceID] > 0 {
			return nil, 0, fmt.Errorf("invoice %s appears twice in the allocation", r.InvoiceID)
		}
		if r.Amount > d.Balance {
			return nil, 0, ErrOverAllocate
		}
		// Part payment is checked per invoice, not on the total: paying Term 1 in
		// full and half of Term 2 is still a part payment of Term 2.
		if !p.AllowPartPayment && r.Amount < d.Balance {
			return nil, 0, ErrPartPayment
		}
		settled[r.InvoiceID] = r.Amount
		total += r.Amount
		parts = append(parts, Allocation{
			InvoiceID: r.InvoiceID,
			TermName:  d.TermName,
			Sequence:  d.Sequence,
			Amount:    r.Amount,
		})
	}

	if total > amount {
		return nil, 0, ErrOverPayment
	}

	if !p.AllowOutOfOrder {
		if err := assertInOrder(parts, ordered, settled); err != nil {
			return nil, 0, err
		}
	}

	sort.SliceStable(parts, func(a, b int) bool { return parts[a].Sequence < parts[b].Sequence })
	return parts, amount - total, nil
}

// assertInOrder refuses a payment that skips an earlier unpaid instalment.
func assertInOrder(parts []Allocation, ordered []Outstanding, settled map[uuid.UUID]ledger.Money) error {
	// The highest instalment being paid.
	highest := -1
	for _, a := range parts {
		if a.Sequence > highest {
			highest = a.Sequence
		}
	}
	if highest < 0 {
		return nil
	}
	for _, d := range ordered {
		if d.Sequence >= highest || d.Balance <= 0 {
			continue
		}
		// An earlier instalment must be cleared, either already or by this payment.
		if settled[d.InvoiceID] < d.Balance {
			return fmt.Errorf("%w: %s is unpaid", ErrOutOfOrder, d.TermName)
		}
	}
	return nil
}

// sortDues puts instalments in the order a school works through them: by term
// sequence, then by due date, then by id so the result never depends on the
// order rows came back in.
func sortDues(d []Outstanding) {
	sort.SliceStable(d, func(a, b int) bool {
		if d[a].Sequence != d[b].Sequence {
			return d[a].Sequence < d[b].Sequence
		}
		if d[a].DueDate != d[b].DueDate {
			return d[a].DueDate < d[b].DueDate
		}
		return d[a].InvoiceID.String() < d[b].InvoiceID.String()
	})
}

// ─── postings ────────────────────────────────────────────────────────────────

// InvoicePosting builds the double entry that raising a bill represents.
//
//	DR  Fee Receivable        net         (the parent now owes this)
//	DR  Fee Concession        concession  (what the school chose to give away)
//	    CR  Fee Income / …    gross       (per head, at its own account)
//
// The concession is a debit to an expense account rather than a smaller credit
// to income, because "what did this school give away this year, and to whom" is
// a question the owner asks every year, and a netted-down income figure cannot
// answer it.
//
// Lines that would be zero are omitted: the ledger requires exactly one non-zero
// side per line, so a fully-waived invoice posts concession against income with
// no receivable line at all — which is exactly what it means.
func InvoicePosting(inv Invoice, lines []InvoiceLine) ledger.Posting {
	p := ledger.Posting{
		BranchID:  inv.BranchID,
		RefType:   ledger.RefFeeInvoice,
		RefID:     &inv.ID,
		Narration: fmt.Sprintf("Fee invoice — %s", inv.TermName),
	}

	if inv.Net.IsPositive() {
		p.Lines = append(p.Lines, ledger.Line{
			AccountCode: ledger.AccFeeReceivable,
			Debit:       inv.Net,
			StudentID:   &inv.StudentID,
			Narration:   inv.TermName,
		})
	}
	if inv.Concession.IsPositive() {
		p.Lines = append(p.Lines, ledger.Line{
			AccountCode: ledger.AccFeeConcession,
			Debit:       inv.Concession,
			StudentID:   &inv.StudentID,
			Narration:   "Concession — " + inv.TermName,
		})
	}

	// One credit per account, not per line: a school with five heads all pointing
	// at 4000 should see one income line, not five identical ones.
	for _, code := range creditOrder(lines) {
		var sum ledger.Money
		for _, l := range lines {
			if l.AccountCode == code {
				sum += l.Gross
			}
		}
		if !sum.IsPositive() {
			continue
		}
		p.Lines = append(p.Lines, ledger.Line{
			AccountCode: code,
			Credit:      sum,
			StudentID:   &inv.StudentID,
			Narration:   inv.TermName,
		})
	}
	return p
}

func creditOrder(lines []InvoiceLine) []string {
	seen := map[string]struct{}{}
	var out []string
	for _, l := range lines {
		if _, dup := seen[l.AccountCode]; dup {
			continue
		}
		seen[l.AccountCode] = struct{}{}
		out = append(out, l.AccountCode)
	}
	sort.Strings(out)
	return out
}

// PaymentPosting builds the double entry for money received.
//
//	DR  Cash / Bank / …       amount     (at the account the payment mode names)
//	    CR  Fee Receivable    allocated  (the debt this settles)
//	    CR  Fee in Advance    advance    (money held, not yet earned)
//
// The advance line is what stops a school reading its cash balance as income. A
// parent paying next year's fees in March has not given the school revenue; they
// have given it a liability with cash attached.
func PaymentPosting(pay Payment) ledger.Posting {
	p := ledger.Posting{
		BranchID:  pay.BranchID,
		RefType:   ledger.RefFeePayment,
		RefID:     &pay.ID,
		Narration: fmt.Sprintf("Fee received — receipt %s (%s)", pay.ReceiptNo, pay.ModeName),
	}

	p.Lines = append(p.Lines, ledger.Line{
		AccountCode: pay.AccountCode,
		Debit:       pay.Amount,
		StudentID:   &pay.StudentID,
		Narration:   "Receipt " + pay.ReceiptNo,
	})
	if pay.Allocated.IsPositive() {
		p.Lines = append(p.Lines, ledger.Line{
			AccountCode: ledger.AccFeeReceivable,
			Credit:      pay.Allocated,
			StudentID:   &pay.StudentID,
			Narration:   "Receipt " + pay.ReceiptNo,
		})
	}
	if pay.Advance.IsPositive() {
		p.Lines = append(p.Lines, ledger.Line{
			AccountCode: ledger.AccFeeInAdvance,
			Credit:      pay.Advance,
			StudentID:   &pay.StudentID,
			Narration:   "Advance against receipt " + pay.ReceiptNo,
		})
	}
	return p
}

// ─── late fees ───────────────────────────────────────────────────────────────

// EstimateLateFee applies a branch's late-fee policy to one overdue invoice.
//
// An estimate, not a charge: nothing here writes to the ledger. The dues screen
// shows what the policy would add so the counter can tell a parent, and the
// engine that actually raises it is R8. Shipping the calculation now means the
// policy a school configures today is not a setting that does nothing.
func EstimateLateFee(mode string, value, cap ledger.Money, outstanding ledger.Money, daysLate int) ledger.Money {
	if daysLate <= 0 || outstanding <= 0 {
		return 0
	}

	var fee ledger.Money
	switch mode {
	case "flat":
		fee = value
	case "per_day":
		fee = value * ledger.Money(daysLate)
	case "percent":
		fee = percentOf(outstanding, int64(value))
	default: // "none", and anything a future migration adds but this build has not learned
		return 0
	}

	if cap > 0 && fee > cap {
		fee = cap
	}
	return fee
}
