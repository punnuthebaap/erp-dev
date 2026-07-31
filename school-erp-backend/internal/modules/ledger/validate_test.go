package ledger

import (
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func rupees(t *testing.T, s string) Money {
	t.Helper()
	m, err := ParseMoney(s)
	if err != nil {
		t.Fatalf("ParseMoney(%q): %v", s, err)
	}
	return m
}

// A fee invoice: the family now owes ₹15,000 and the school has earned it.
func invoice(t *testing.T) Posting {
	t.Helper()
	return Posting{
		BranchID:  uuid.New(),
		RefType:   RefFeeInvoice,
		Narration: "Term 1 fees",
		Lines: []Line{
			{AccountCode: AccFeeReceivable, Debit: rupees(t, "15000.00")},
			{AccountCode: AccFeeIncome, Credit: rupees(t, "15000.00")},
		},
	}
}

func TestValidatePostingAcceptsABalancedInvoice(t *testing.T) {
	if err := ValidatePosting(invoice(t)); err != nil {
		t.Fatalf("a balanced posting was rejected: %v", err)
	}
}

// The invariant the whole module exists for.
func TestValidatePostingRejectsUnbalanced(t *testing.T) {
	p := invoice(t)
	p.Lines[1].Credit = rupees(t, "14000.00")

	err := ValidatePosting(p)
	if !errors.Is(err, ErrUnbalanced) {
		t.Fatalf("expected ErrUnbalanced, got %v", err)
	}
	// The message must name the discrepancy — "does not balance" alone sends
	// somebody to read 40 lines of a payroll posting by eye.
	if got := err.Error(); !strings.Contains(got, "1000.00") {
		t.Fatalf("error should state the amount it is out by, got %q", got)
	}
}

// Off by one paisa is the case a float-based ledger produces and a human never
// spots. It must fail exactly as hard as being off by a lakh.
func TestValidatePostingRejectsOnePaisaImbalance(t *testing.T) {
	p := invoice(t)
	p.Lines[1].Credit = rupees(t, "14999.99")

	if err := ValidatePosting(p); !errors.Is(err, ErrUnbalanced) {
		t.Fatalf("a one-paisa imbalance must be rejected, got %v", err)
	}
}

func TestValidatePostingRejectsSingleLine(t *testing.T) {
	p := invoice(t)
	p.Lines = p.Lines[:1]

	if err := ValidatePosting(p); !errors.Is(err, ErrNoLines) {
		t.Fatalf("expected ErrNoLines, got %v", err)
	}
}

// A negative debit is a credit written backwards. Permitting it means one
// posting has four spellings and SUM(debit) stops meaning anything.
func TestValidatePostingRejectsNegativeAmounts(t *testing.T) {
	p := invoice(t)
	p.Lines[0].Debit = rupees(t, "-15000.00")
	p.Lines[1].Credit = rupees(t, "-15000.00")

	if err := ValidatePosting(p); !errors.Is(err, ErrNegative) {
		t.Fatalf("expected ErrNegative, got %v", err)
	}
}

func TestValidatePostingRejectsLineWithBothSides(t *testing.T) {
	p := invoice(t)
	p.Lines[0].Credit = rupees(t, "15000.00")

	if err := ValidatePosting(p); !errors.Is(err, ErrLineBothSides) {
		t.Fatalf("expected ErrLineBothSides, got %v", err)
	}
}

func TestValidatePostingRejectsEmptyLine(t *testing.T) {
	p := invoice(t)
	p.Lines = append(p.Lines, Line{AccountCode: AccCash})

	if err := ValidatePosting(p); !errors.Is(err, ErrLineNoSide) {
		t.Fatalf("expected ErrLineNoSide, got %v", err)
	}
}

func TestValidatePostingRequiresAccountBranchAndRef(t *testing.T) {
	p := invoice(t)
	p.Lines[0].AccountCode = ""
	if err := ValidatePosting(p); !errors.Is(err, ErrNoAccount) {
		t.Fatalf("expected ErrNoAccount, got %v", err)
	}

	p = invoice(t)
	p.BranchID = uuid.Nil
	if err := ValidatePosting(p); !errors.Is(err, ErrNoBranch) {
		t.Fatalf("expected ErrNoBranch, got %v", err)
	}

	p = invoice(t)
	p.RefType = ""
	if err := ValidatePosting(p); !errors.Is(err, ErrNoRefType) {
		t.Fatalf("expected ErrNoRefType, got %v", err)
	}
}

// A part payment across several heads: many lines, still balanced.
func TestValidatePostingAcceptsMultiLine(t *testing.T) {
	p := Posting{
		BranchID:  uuid.New(),
		RefType:   RefFeePayment,
		Narration: "Part payment, cash + concession",
		Lines: []Line{
			{AccountCode: AccCash, Debit: rupees(t, "12000.00")},
			{AccountCode: AccFeeConcession, Debit: rupees(t, "3000.00")},
			{AccountCode: AccFeeReceivable, Credit: rupees(t, "15000.00")},
		},
	}
	if err := ValidatePosting(p); err != nil {
		t.Fatalf("multi-line posting rejected: %v", err)
	}
}

// A hundred instalments must total exactly, with no rounding drift.
func TestValidatePostingHandlesManySmallLines(t *testing.T) {
	p := Posting{BranchID: uuid.New(), RefType: RefFeePayment, Narration: "Bulk"}
	var total Money
	for i := 0; i < 100; i++ {
		amt := rupees(t, "333.33")
		p.Lines = append(p.Lines, Line{AccountCode: AccFeeReceivable, Credit: amt})
		total += amt
	}
	p.Lines = append(p.Lines, Line{AccountCode: AccCash, Debit: total})

	if err := ValidatePosting(p); err != nil {
		t.Fatalf("exact-sum posting rejected: %v", err)
	}
	if total.String() != "33333.00" {
		t.Fatalf("100 x 333.33 = %s", total)
	}
}

// Signed is what turns raw debit/credit into the figure a report prints. Getting
// it backwards inverts every number the account appears in.
func TestAccountSignedFollowsNormalBalance(t *testing.T) {
	cash := Account{Type: "asset", NormalBalance: "debit"}
	if got := cash.Signed(rupees(t, "500.00"), 0); got.String() != "500.00" {
		t.Fatalf("cash debit should increase cash, got %s", got)
	}
	if got := cash.Signed(0, rupees(t, "500.00")); got.String() != "-500.00" {
		t.Fatalf("cash credit should decrease cash, got %s", got)
	}

	income := Account{Type: "income", NormalBalance: "credit"}
	if got := income.Signed(0, rupees(t, "500.00")); got.String() != "500.00" {
		t.Fatalf("income credit should increase income, got %s", got)
	}
	if got := income.Signed(rupees(t, "500.00"), 0); got.String() != "-500.00" {
		t.Fatalf("income debit should decrease income, got %s", got)
	}
}
