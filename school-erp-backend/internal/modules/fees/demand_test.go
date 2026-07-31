package fees

import (
	"testing"

	"github.com/google/uuid"

	"github.com/school-erp/backend/internal/modules/ledger"
)

func money(t *testing.T, s string) ledger.Money {
	t.Helper()
	m, err := ledger.ParseMoney(s)
	if err != nil {
		t.Fatalf("ParseMoney(%q): %v", s, err)
	}
	return m
}

// Three terms, two heads: tuition every term, admission once in term 1.
type fixture struct {
	terms     map[uuid.UUID]Term
	termIDs   []uuid.UUID
	tuition   uuid.UUID
	admission uuid.UUID
	items     []Item
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	f := fixture{terms: map[uuid.UUID]Term{}, tuition: uuid.New(), admission: uuid.New()}

	for i := 1; i <= 3; i++ {
		id := uuid.New()
		f.termIDs = append(f.termIDs, id)
		f.terms[id] = Term{ID: id, Name: "Term " + string(rune('0'+i)), Sequence: i, DueDate: "2026-0" + string(rune('0'+i)) + "-01"}
		f.items = append(f.items, Item{
			FeeHeadID: f.tuition, HeadCode: "TUITION", HeadName: "Tuition Fee",
			TermID: id, TermName: f.terms[id].Name, Sequence: i,
			Amount: money(t, "5000.00"),
		})
	}
	f.items = append(f.items, Item{
		FeeHeadID: f.admission, HeadCode: "ADMISSION", HeadName: "Admission Fee",
		TermID: f.termIDs[0], TermName: "Term 1", Sequence: 1,
		Amount: money(t, "10000.00"),
	})
	return f
}

func TestComputeDemandWithoutConcessions(t *testing.T) {
	f := newFixture(t)
	d := ComputeDemand(f.items, nil, f.terms)

	if got := d.Gross.String(); got != "25000.00" {
		t.Fatalf("gross = %s, want 25000.00", got)
	}
	if got := d.Net.String(); got != "25000.00" {
		t.Fatalf("net = %s, want 25000.00", got)
	}
	if len(d.Terms) != 3 {
		t.Fatalf("expected 3 terms, got %d", len(d.Terms))
	}
	// Terms must come out in the order a parent reads them.
	for i, term := range d.Terms {
		if term.Sequence != i+1 {
			t.Fatalf("term %d has sequence %d", i, term.Sequence)
		}
	}
	if got := d.Terms[0].Net.String(); got != "15000.00" {
		t.Fatalf("term 1 net = %s, want 15000.00 (tuition + admission)", got)
	}
}

func TestPercentConcessionAppliesPerLine(t *testing.T) {
	f := newFixture(t)
	pct := "10"
	d := ComputeDemand(f.items, []Concession{{Reason: "Staff ward", Percent: &pct}}, f.terms)

	if got := d.Concession.String(); got != "2500.00" {
		t.Fatalf("concession = %s, want 2500.00 (10%% of 25000)", got)
	}
	if got := d.Net.String(); got != "22500.00" {
		t.Fatalf("net = %s, want 22500.00", got)
	}
}

func TestPercentConcessionScopedToOneHead(t *testing.T) {
	f := newFixture(t)
	pct := "50"
	d := ComputeDemand(f.items, []Concession{
		{Reason: "Transport waived", FeeHeadID: &f.admission, Percent: &pct},
	}, f.terms)

	// Half of the ₹10,000 admission fee only; tuition untouched.
	if got := d.Concession.String(); got != "5000.00" {
		t.Fatalf("concession = %s, want 5000.00", got)
	}
	if got := d.Net.String(); got != "20000.00" {
		t.Fatalf("net = %s, want 20000.00", got)
	}
}

// The rule that is easy to get wrong: a flat waiver is a single sum, not a
// per-term one. Applying ₹1,000 to each of three terms gives away ₹3,000.
func TestFlatConcessionIsAppliedOnceAndSpread(t *testing.T) {
	f := newFixture(t)
	amt := money(t, "1000.00")
	d := ComputeDemand(f.items, []Concession{{Reason: "Sibling discount", Amount: &amt}}, f.terms)

	if got := d.Concession.String(); got != "1000.00" {
		t.Fatalf("concession = %s, want exactly 1000.00 spread across the year", got)
	}
	if got := d.Net.String(); got != "24000.00" {
		t.Fatalf("net = %s, want 24000.00", got)
	}
}

// The allocation must be exact: the parts always sum to the whole, with no
// paisa lost to truncation.
func TestFlatConcessionSpreadIsExact(t *testing.T) {
	f := newFixture(t)
	// ₹100 across four lines of unequal size does not divide evenly.
	amt := money(t, "100.00")
	d := ComputeDemand(f.items, []Concession{{Reason: "Odd amount", Amount: &amt}}, f.terms)

	var sum ledger.Money
	for _, term := range d.Terms {
		for _, l := range term.Lines {
			sum += l.Concession
		}
	}
	if sum != amt {
		t.Fatalf("concession lines sum to %s, want exactly %s", sum, amt)
	}
	if d.Gross-d.Concession != d.Net {
		t.Fatalf("gross %s - concession %s != net %s", d.Gross, d.Concession, d.Net)
	}
}

func TestFlatConcessionCannotExceedTheBill(t *testing.T) {
	f := newFixture(t)
	amt := money(t, "999999.00")
	d := ComputeDemand(f.items, []Concession{{Reason: "Typo", Amount: &amt}}, f.terms)

	if got := d.Concession.String(); got != "25000.00" {
		t.Fatalf("concession = %s, want it capped at the gross 25000.00", got)
	}
	if !d.Net.IsZero() {
		t.Fatalf("net = %s, want 0.00 — never negative", d.Net)
	}
}

// Two concessions both apply against the gross, not one against the other's
// result. "20% off and a ₹500 sibling discount" is what a school means.
func TestConcessionsStack(t *testing.T) {
	f := newFixture(t)
	pct := "10"
	amt := money(t, "500.00")
	d := ComputeDemand(f.items, []Concession{
		{Reason: "Staff ward", Percent: &pct},
		{Reason: "Sibling", Amount: &amt},
	}, f.terms)

	if got := d.Concession.String(); got != "3000.00" {
		t.Fatalf("concession = %s, want 2500.00 + 500.00", got)
	}
	if got := d.Net.String(); got != "22000.00" {
		t.Fatalf("net = %s, want 22000.00", got)
	}
}

func TestPercentIsExactForAwkwardRates(t *testing.T) {
	f := newFixture(t)
	pct := "12.5"
	d := ComputeDemand(f.items, []Concession{
		{Reason: "Merit", FeeHeadID: &f.admission, Percent: &pct},
	}, f.terms)

	// 12.5% of 10,000 = 1,250 exactly.
	if got := d.Concession.String(); got != "1250.00" {
		t.Fatalf("concession = %s, want 1250.00", got)
	}
}

// Rounding must not quietly favour the school on every discount.
func TestPercentRoundsHalfUp(t *testing.T) {
	// 33.33% of 1.00 = 0.3333 → 0.33; 50% of 0.01 = 0.005 → 0.01.
	if got := percentOf(100, 3333); got != 33 {
		t.Fatalf("33.33%% of 1.00 = %d paise, want 33", got)
	}
	if got := percentOf(1, 5000); got != 1 {
		t.Fatalf("50%% of 0.01 = %d paise, want 1 (half up)", got)
	}
}

func TestAllocateIsExactAndProportional(t *testing.T) {
	cases := []struct {
		total   ledger.Money
		weights []ledger.Money
	}{
		{10000, []ledger.Money{100, 100, 100}},          // does not divide evenly
		{1, []ledger.Money{1, 1, 1}},                    // one paisa, three ways
		{99999, []ledger.Money{33333, 33333, 33333}},    //
		{500000, []ledger.Money{100000, 250000, 50000}}, // unequal
	}
	for _, c := range cases {
		got := allocate(c.total, c.weights)
		var sum ledger.Money
		for _, g := range got {
			sum += g
			if g.IsNegative() {
				t.Fatalf("allocate produced a negative share: %v", got)
			}
		}
		if sum != c.total {
			t.Fatalf("allocate(%d, %v) summed to %d, want %d", c.total, c.weights, sum, c.total)
		}
	}
}

func TestAllocateHandlesEdgeCases(t *testing.T) {
	if got := allocate(1000, nil); len(got) != 0 {
		t.Fatalf("no weights should give no shares, got %v", got)
	}
	if got := allocate(0, []ledger.Money{100, 200}); got[0] != 0 || got[1] != 0 {
		t.Fatalf("zero total should give zero shares, got %v", got)
	}
	// All-zero weights must not divide by zero.
	if got := allocate(500, []ledger.Money{0, 0}); got[0] != 0 || got[1] != 0 {
		t.Fatalf("zero weights should give zero shares, got %v", got)
	}
}

func TestConcessionScopedToOneTerm(t *testing.T) {
	f := newFixture(t)
	amt := money(t, "2000.00")
	term2 := f.termIDs[1]
	d := ComputeDemand(f.items, []Concession{
		{Reason: "Hardship, term 2", TermID: &term2, Amount: &amt},
	}, f.terms)

	if got := d.Terms[1].Concession.String(); got != "2000.00" {
		t.Fatalf("term 2 concession = %s, want 2000.00", got)
	}
	if !d.Terms[0].Concession.IsZero() || !d.Terms[2].Concession.IsZero() {
		t.Fatal("a term-scoped concession leaked into other terms")
	}
}
