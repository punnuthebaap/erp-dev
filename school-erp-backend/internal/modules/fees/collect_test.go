package fees

import (
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/school-erp/backend/internal/modules/ledger"
)

// `money` lives in demand_test.go — same package, same helper.

// ─── receipt numbers ─────────────────────────────────────────────────────────

func TestFormatReceiptNo(t *testing.T) {
	tok := ReceiptTokens{Prefix: "RCP", Session: "2026-27", Branch: "MAIN", Seq: 42, Pad: 5}

	cases := []struct {
		name, format, want string
	}{
		{"default", "{PREFIX}/{SESSION}/{SEQ}", "RCP/2026-27/00042"},
		{"branch numbering", "{BRANCH}-{SEQ}", "MAIN-00042"},
		{"bare sequence", "{SEQ}", "00042"},
		{"a real school's", "DPS/RNC/{SESSION}/{SEQ}", "DPS/RNC/2026-27/00042"},
		{"repeated token", "{SEQ}-{SEQ}", "00042-00042"},
		// Left visible rather than blanked, so a school that mistypes sees it in
		// the preview instead of getting a receipt number with a hole in it.
		{"unknown token survives", "{YEAR}/{SEQ}", "{YEAR}/00042"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := FormatReceiptNo(c.format, tok); got != c.want {
				t.Errorf("FormatReceiptNo(%q) = %q, want %q", c.format, got, c.want)
			}
		})
	}
}

func TestFormatReceiptNoPadding(t *testing.T) {
	cases := []struct {
		pad  int
		seq  int64
		want string
	}{
		{1, 7, "7"},
		{5, 7, "00007"},
		{5, 123456, "123456"}, // a school past its padding keeps counting, not wraps
		{0, 7, "7"},           // clamped up
		{99, 7, "000000000007"},
	}
	for _, c := range cases {
		got := FormatReceiptNo("{SEQ}", ReceiptTokens{Seq: c.seq, Pad: c.pad})
		if got != c.want {
			t.Errorf("pad=%d seq=%d: got %q, want %q", c.pad, c.seq, got, c.want)
		}
	}
}

// ─── allocation ──────────────────────────────────────────────────────────────

func dues(t *testing.T, amounts ...string) []Outstanding {
	t.Helper()
	out := make([]Outstanding, len(amounts))
	for i, a := range amounts {
		out[i] = Outstanding{
			InvoiceID: uuid.New(),
			Sequence:  i + 1,
			DueDate:   []string{"2026-04-10", "2026-07-10", "2026-10-10", "2027-01-10"}[i%4],
			TermName:  []string{"Term 1", "Term 2", "Term 3", "Term 4"}[i%4],
			Balance:   money(t, a),
		}
	}
	return out
}

func TestAutoAllocateOldestFirst(t *testing.T) {
	d := dues(t, "5000.00", "5000.00", "5000.00")

	parts, advance := AutoAllocate(money(t, "7500.00"), d)

	if len(parts) != 2 {
		t.Fatalf("expected 2 allocations, got %d", len(parts))
	}
	if parts[0].InvoiceID != d[0].InvoiceID || parts[0].Amount != money(t, "5000.00") {
		t.Errorf("first allocation should clear Term 1 in full, got %+v", parts[0])
	}
	if parts[1].InvoiceID != d[1].InvoiceID || parts[1].Amount != money(t, "2500.00") {
		t.Errorf("second allocation should part-pay Term 2, got %+v", parts[1])
	}
	if !advance.IsZero() {
		t.Errorf("advance = %s, want 0", advance)
	}
}

// Order of the input must not change the outcome — rows come back from Postgres
// in whatever order it likes.
func TestAutoAllocateIgnoresInputOrder(t *testing.T) {
	d := dues(t, "5000.00", "5000.00", "5000.00")
	shuffled := []Outstanding{d[2], d[0], d[1]}

	parts, _ := AutoAllocate(money(t, "6000.00"), shuffled)

	if parts[0].InvoiceID != d[0].InvoiceID {
		t.Errorf("oldest instalment should be settled first regardless of row order")
	}
	if parts[1].Amount != money(t, "1000.00") {
		t.Errorf("remainder should fall to Term 2, got %s", parts[1].Amount)
	}
}

func TestAutoAllocateOverpaymentBecomesAdvance(t *testing.T) {
	d := dues(t, "5000.00", "5000.00")

	parts, advance := AutoAllocate(money(t, "12000.00"), d)

	if len(parts) != 2 {
		t.Fatalf("expected both invoices cleared, got %d allocations", len(parts))
	}
	// The surplus must not be silently absorbed: it is a liability, and the
	// posting credits Fee in Advance with exactly this figure.
	if advance != money(t, "2000.00") {
		t.Errorf("advance = %s, want 2000.00", advance)
	}
}

func TestAutoAllocateExactPayment(t *testing.T) {
	d := dues(t, "1234.56", "8765.44")

	parts, advance := AutoAllocate(money(t, "10000.00"), d)

	var total ledger.Money
	for _, p := range parts {
		total += p.Amount
	}
	if total != money(t, "10000.00") || !advance.IsZero() {
		t.Errorf("allocated %s + advance %s, want 10000.00 + 0", total, advance)
	}
}

func TestAutoAllocateNothingOutstanding(t *testing.T) {
	parts, advance := AutoAllocate(money(t, "5000.00"), nil)

	if len(parts) != 0 {
		t.Errorf("expected no allocations, got %d", len(parts))
	}
	// A payment from a parent who owes nothing is an advance, not an error: it is
	// how next year's fees get paid in March.
	if advance != money(t, "5000.00") {
		t.Errorf("advance = %s, want the whole payment", advance)
	}
}

// ─── explicit allocation against policy ──────────────────────────────────────

var permissive = Policy{AllowPartPayment: true, AllowOutOfOrder: true}

func TestValidateAllocationsHappyPath(t *testing.T) {
	d := dues(t, "5000.00", "5000.00")
	req := []AllocationRequest{{InvoiceID: d[0].InvoiceID, Amount: money(t, "5000.00")}}

	parts, advance, err := ValidateAllocations(money(t, "5000.00"), req, d, permissive)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(parts) != 1 || parts[0].TermName != "Term 1" {
		t.Errorf("expected one allocation naming Term 1, got %+v", parts)
	}
	if !advance.IsZero() {
		t.Errorf("advance = %s, want 0", advance)
	}
}

func TestValidateAllocationsRejectsOverAllocation(t *testing.T) {
	d := dues(t, "5000.00")
	req := []AllocationRequest{{InvoiceID: d[0].InvoiceID, Amount: money(t, "6000.00")}}

	if _, _, err := ValidateAllocations(money(t, "6000.00"), req, d, permissive); !errors.Is(err, ErrOverAllocate) {
		t.Errorf("err = %v, want ErrOverAllocate", err)
	}
}

func TestValidateAllocationsRejectsAllocatingMoreThanPaid(t *testing.T) {
	d := dues(t, "5000.00", "5000.00")
	req := []AllocationRequest{
		{InvoiceID: d[0].InvoiceID, Amount: money(t, "5000.00")},
		{InvoiceID: d[1].InvoiceID, Amount: money(t, "5000.00")},
	}

	// ₹10,000 of allocations against a ₹6,000 payment: the ledger would balance
	// but the school would be short ₹4,000 of actual cash.
	if _, _, err := ValidateAllocations(money(t, "6000.00"), req, d, permissive); !errors.Is(err, ErrOverPayment) {
		t.Errorf("err = %v, want ErrOverPayment", err)
	}
}

func TestValidateAllocationsUnknownInvoice(t *testing.T) {
	d := dues(t, "5000.00")
	req := []AllocationRequest{{InvoiceID: uuid.New(), Amount: money(t, "100.00")}}

	// A 'not outstanding for this student' rather than a silent skip: allocating
	// to another child's invoice is the mistake this catches.
	if _, _, err := ValidateAllocations(money(t, "100.00"), req, d, permissive); !errors.Is(err, ErrUnknownDue) {
		t.Errorf("err = %v, want ErrUnknownDue", err)
	}
}

func TestValidateAllocationsPartPaymentPolicy(t *testing.T) {
	d := dues(t, "5000.00")
	req := []AllocationRequest{{InvoiceID: d[0].InvoiceID, Amount: money(t, "2000.00")}}

	strict := Policy{AllowPartPayment: false, AllowOutOfOrder: true}
	if _, _, err := ValidateAllocations(money(t, "2000.00"), req, d, strict); !errors.Is(err, ErrPartPayment) {
		t.Errorf("err = %v, want ErrPartPayment", err)
	}

	// The same request is fine at a school that allows it — the rule is the
	// school's, not ours.
	if _, _, err := ValidateAllocations(money(t, "2000.00"), req, d, permissive); err != nil {
		t.Errorf("permissive policy should accept a part payment, got %v", err)
	}
}

func TestValidateAllocationsOutOfOrderPolicy(t *testing.T) {
	d := dues(t, "5000.00", "5000.00")
	// Paying Term 2 while Term 1 is untouched.
	req := []AllocationRequest{{InvoiceID: d[1].InvoiceID, Amount: money(t, "5000.00")}}

	strict := Policy{AllowPartPayment: true, AllowOutOfOrder: false}
	_, _, err := ValidateAllocations(money(t, "5000.00"), req, d, strict)
	if !errors.Is(err, ErrOutOfOrder) {
		t.Fatalf("err = %v, want ErrOutOfOrder", err)
	}
	// The message has to name the instalment, or the clerk cannot tell the parent
	// what is actually blocking the payment.
	if !strings.Contains(err.Error(), "Term 1") {
		t.Errorf("error should name the unpaid term, got %q", err)
	}

	if _, _, err := ValidateAllocations(money(t, "5000.00"), req, d, permissive); err != nil {
		t.Errorf("a school allowing out-of-order payment should accept this, got %v", err)
	}
}

// Clearing Term 1 and Term 2 in one payment is in order, even though Term 2 is
// not the oldest — the earlier instalment is being settled by this very payment.
func TestValidateAllocationsInOrderWhenBothSettled(t *testing.T) {
	d := dues(t, "5000.00", "5000.00")
	req := []AllocationRequest{
		{InvoiceID: d[0].InvoiceID, Amount: money(t, "5000.00")},
		{InvoiceID: d[1].InvoiceID, Amount: money(t, "5000.00")},
	}

	strict := Policy{AllowPartPayment: true, AllowOutOfOrder: false}
	if _, _, err := ValidateAllocations(money(t, "10000.00"), req, d, strict); err != nil {
		t.Errorf("settling both instalments together is in order, got %v", err)
	}
}

func TestValidateAllocationsRejectsDuplicateInvoice(t *testing.T) {
	d := dues(t, "5000.00")
	req := []AllocationRequest{
		{InvoiceID: d[0].InvoiceID, Amount: money(t, "2000.00")},
		{InvoiceID: d[0].InvoiceID, Amount: money(t, "2000.00")},
	}

	if _, _, err := ValidateAllocations(money(t, "4000.00"), req, d, permissive); err == nil {
		t.Error("the same invoice twice in one allocation should be refused")
	}
}

func TestValidateAllocationsUnderPaymentLeavesAdvance(t *testing.T) {
	d := dues(t, "5000.00")
	req := []AllocationRequest{{InvoiceID: d[0].InvoiceID, Amount: money(t, "5000.00")}}

	_, advance, err := ValidateAllocations(money(t, "6000.00"), req, d, permissive)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if advance != money(t, "1000.00") {
		t.Errorf("advance = %s, want 1000.00", advance)
	}
}

// ─── postings balance ────────────────────────────────────────────────────────

func TestInvoicePostingBalances(t *testing.T) {
	inv := Invoice{
		ID: uuid.New(), BranchID: uuid.New(), StudentID: uuid.New(),
		TermName:   "Term 1",
		Gross:      money(t, "27000.00"),
		Concession: money(t, "3700.00"),
		Net:        money(t, "23300.00"),
	}
	lines := []InvoiceLine{
		{AccountCode: "4000", Gross: money(t, "25000.00")},
		{AccountCode: "2100", Gross: money(t, "2000.00")},
	}

	p := InvoicePosting(inv, lines)
	if err := ledger.ValidatePosting(p); err != nil {
		t.Fatalf("invoice posting is not valid: %v", err)
	}

	debit, credit := p.Totals()
	if debit != credit || debit != money(t, "27000.00") {
		t.Errorf("debit %s / credit %s, want both 27000.00", debit, credit)
	}
}

// A caution deposit must land on the liability account, never on income: it is
// money held, not earned, and getting this wrong overstates revenue every year.
func TestInvoicePostingKeepsRefundableOffIncome(t *testing.T) {
	inv := Invoice{
		ID: uuid.New(), BranchID: uuid.New(), StudentID: uuid.New(),
		TermName: "Term 1",
		Gross:    money(t, "2000.00"), Net: money(t, "2000.00"),
	}
	lines := []InvoiceLine{{AccountCode: ledger.AccSecurityDeposit, Gross: money(t, "2000.00")}}

	p := InvoicePosting(inv, lines)
	for _, l := range p.Lines {
		if l.AccountCode == ledger.AccFeeIncome {
			t.Fatal("a refundable head must not credit fee income")
		}
	}
	if err := ledger.ValidatePosting(p); err != nil {
		t.Fatalf("posting is not valid: %v", err)
	}
}

// Five heads all pointing at 4000 should credit it once, not five times.
func TestInvoicePostingMergesAccounts(t *testing.T) {
	inv := Invoice{
		ID: uuid.New(), BranchID: uuid.New(), StudentID: uuid.New(),
		Gross: money(t, "300.00"), Net: money(t, "300.00"),
	}
	lines := []InvoiceLine{
		{AccountCode: "4000", Gross: money(t, "100.00")},
		{AccountCode: "4000", Gross: money(t, "100.00")},
		{AccountCode: "4000", Gross: money(t, "100.00")},
	}

	p := InvoicePosting(inv, lines)
	if len(p.Lines) != 2 {
		t.Fatalf("expected 2 lines (one debit, one merged credit), got %d", len(p.Lines))
	}
	if err := ledger.ValidatePosting(p); err != nil {
		t.Fatalf("posting is not valid: %v", err)
	}
}

// A fully-waived invoice has no receivable at all: nobody owes anything. The
// posting still has to balance — concession against income — or the school's
// giveaway never appears in its books.
func TestInvoicePostingFullyWaived(t *testing.T) {
	inv := Invoice{
		ID: uuid.New(), BranchID: uuid.New(), StudentID: uuid.New(),
		Gross: money(t, "5000.00"), Concession: money(t, "5000.00"), Net: 0,
	}
	lines := []InvoiceLine{{AccountCode: "4000", Gross: money(t, "5000.00")}}

	p := InvoicePosting(inv, lines)
	if err := ledger.ValidatePosting(p); err != nil {
		t.Fatalf("a fully-waived invoice must still post: %v", err)
	}
	for _, l := range p.Lines {
		if l.AccountCode == ledger.AccFeeReceivable {
			t.Error("nothing is receivable on a fully-waived invoice")
		}
	}
}

func TestPaymentPostingBalances(t *testing.T) {
	pay := Payment{
		ID: uuid.New(), BranchID: uuid.New(), StudentID: uuid.New(),
		ReceiptNo: "RCP/2026-27/00042", ModeName: "Cash", AccountCode: ledger.AccCash,
		Amount:    money(t, "12000.00"),
		Allocated: money(t, "10000.00"),
		Advance:   money(t, "2000.00"),
	}

	p := PaymentPosting(pay)
	if err := ledger.ValidatePosting(p); err != nil {
		t.Fatalf("payment posting is not valid: %v", err)
	}
	debit, credit := p.Totals()
	if debit != credit || debit != money(t, "12000.00") {
		t.Errorf("debit %s / credit %s, want both 12000.00", debit, credit)
	}

	var advanceLine bool
	for _, l := range p.Lines {
		if l.AccountCode == ledger.AccFeeInAdvance && l.Credit == money(t, "2000.00") {
			advanceLine = true
		}
	}
	if !advanceLine {
		t.Error("the unallocated remainder must be credited to Fee in Advance, not to income")
	}
}

func TestPaymentPostingPureAdvance(t *testing.T) {
	pay := Payment{
		ID: uuid.New(), BranchID: uuid.New(), StudentID: uuid.New(),
		ReceiptNo: "R1", AccountCode: ledger.AccCash,
		Amount:  money(t, "5000.00"),
		Advance: money(t, "5000.00"),
	}

	p := PaymentPosting(pay)
	if err := ledger.ValidatePosting(p); err != nil {
		t.Fatalf("an advance-only payment must still post: %v", err)
	}
	if len(p.Lines) != 2 {
		t.Errorf("expected cash debit and advance credit, got %d lines", len(p.Lines))
	}
}

// ─── late fee estimation ─────────────────────────────────────────────────────

func TestEstimateLateFee(t *testing.T) {
	out := money(t, "10000.00")

	cases := []struct {
		name  string
		mode  string
		value string
		cap   string
		days  int
		want  string
	}{
		{"none charges nothing", "none", "50.00", "0.00", 30, "0.00"},
		{"flat is once", "flat", "500.00", "0.00", 30, "500.00"},
		{"per day accumulates", "per_day", "50.00", "0.00", 12, "600.00"},
		{"per day respects the cap", "per_day", "50.00", "2000.00", 90, "2000.00"},
		{"percent of outstanding", "percent", "2.00", "0.00", 5, "200.00"},
		{"not yet late", "per_day", "50.00", "0.00", 0, "0.00"},
		{"unknown mode is inert", "compound_daily", "50.00", "0.00", 30, "0.00"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := EstimateLateFee(c.mode, money(t, c.value), money(t, c.cap), out, c.days)
			if got != money(t, c.want) {
				t.Errorf("got %s, want %s", got, c.want)
			}
		})
	}
}

func TestEstimateLateFeeNothingOutstanding(t *testing.T) {
	if got := EstimateLateFee("per_day", money(t, "50.00"), 0, 0, 60); !got.IsZero() {
		t.Errorf("a cleared invoice cannot attract a late fee, got %s", got)
	}
}
