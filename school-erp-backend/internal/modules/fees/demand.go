package fees

import (
	"sort"

	"github.com/google/uuid"

	"github.com/school-erp/backend/internal/modules/ledger"
)

// ComputeDemand turns a structure's items plus a student's concessions into what
// that student actually owes, term by term.
//
// Pure: no database, no clock. This is the arithmetic a parent will check
// against their own receipts, so it is the arithmetic that most needs to be
// testable in isolation.
//
// Two rules do the work:
//
//   - A **percentage** concession applies to each matching line independently.
//     Ten percent off is ten percent off every line it touches.
//
//   - A **flat amount** concession applies ONCE to the total of the lines it
//     matches, then is spread across them in proportion to their size. Applying
//     ₹1,000 off to each of three terms separately would give away ₹3,000, which
//     is not what anyone at the counter meant.
//
// Concessions never take a line below zero, and the spread is exact to the
// paisa — see allocate.
func ComputeDemand(items []Item, concessions []Concession, terms map[uuid.UUID]Term) Demand {
	lines := make([]DueLine, 0, len(items))
	for _, it := range items {
		t := terms[it.TermID]
		lines = append(lines, DueLine{
			TermID:   it.TermID,
			TermName: t.Name,
			Sequence: t.Sequence,
			DueDate:  t.DueDate,
			HeadID:   it.FeeHeadID,
			HeadCode: it.HeadCode,
			HeadName: it.HeadName,
			Gross:    it.Amount,
			Net:      it.Amount,
		})
	}

	for _, c := range concessions {
		applyConcession(lines, c)
	}

	// Net is derived last so a second concession cannot discount an
	// already-discounted figure — every concession is against the gross, which is
	// what a school means by "20% off and a ₹500 sibling discount".
	for i := range lines {
		net := lines[i].Gross - lines[i].Concession
		if net.IsNegative() {
			net = 0
		}
		lines[i].Net = net
	}

	return group(lines)
}

// matches reports whether a concession applies to a line. A null head means
// every head; a null term means every term.
func matches(l DueLine, c Concession) bool {
	if c.FeeHeadID != nil && *c.FeeHeadID != l.HeadID {
		return false
	}
	if c.TermID != nil && *c.TermID != l.TermID {
		return false
	}
	return true
}

func applyConcession(lines []DueLine, c Concession) {
	var idx []int
	for i, l := range lines {
		if matches(l, c) && l.Gross.IsPositive() {
			idx = append(idx, i)
		}
	}
	if len(idx) == 0 {
		return
	}

	if c.Percent != nil {
		pct, err := parsePercent(*c.Percent)
		if err != nil {
			return
		}
		for _, i := range idx {
			lines[i].Concession += percentOf(lines[i].Gross, pct)
		}
		return
	}

	if c.Amount == nil {
		return
	}

	// Never give away more than is owed on the matched lines: a ₹20,000 waiver
	// against a ₹15,000 bill is a data-entry error, not a refund.
	weights := make([]ledger.Money, len(idx))
	var total ledger.Money
	for n, i := range idx {
		weights[n] = lines[i].Gross
		total += lines[i].Gross
	}
	amount := *c.Amount
	if amount > total {
		amount = total
	}

	for n, share := range allocate(amount, weights) {
		lines[idx[n]].Concession += share
	}
}

// allocate splits total across weights in proportion, exactly.
//
// The naive `total * w / sum` per element loses paise to truncation: three equal
// shares of ₹100.00 come to ₹99.99 and the school is out by a paisa on every
// bill. This uses largest-remainder — floor everything, then hand the leftover
// paise to whoever was rounded down hardest — so the parts always sum to the
// whole.
func allocate(total ledger.Money, weights []ledger.Money) []ledger.Money {
	out := make([]ledger.Money, len(weights))
	if len(weights) == 0 || total == 0 {
		return out
	}

	var sum ledger.Money
	for _, w := range weights {
		sum += w
	}
	if sum <= 0 {
		return out
	}

	type rem struct {
		idx int
		rem int64
	}
	remainders := make([]rem, 0, len(weights))

	var handed ledger.Money
	for i, w := range weights {
		// int64 throughout: total and w are paise, and paise * paise stays well
		// inside int64 for any amount a school will ever bill.
		num := int64(total) * int64(w)
		share := ledger.Money(num / int64(sum))
		out[i] = share
		handed += share
		remainders = append(remainders, rem{idx: i, rem: num % int64(sum)})
	}

	left := total - handed
	if left == 0 {
		return out
	}

	// Biggest remainder first; ties broken by index so the result is
	// deterministic and a re-run produces the same bill.
	sort.SliceStable(remainders, func(a, b int) bool {
		if remainders[a].rem != remainders[b].rem {
			return remainders[a].rem > remainders[b].rem
		}
		return remainders[a].idx < remainders[b].idx
	})

	for i := 0; i < len(remainders) && left > 0; i++ {
		out[remainders[i].idx]++
		left--
	}
	return out
}

// parsePercent reads "12.5" into hundredths of a percent (1250), so 12.5% of a
// figure is exact rather than a float multiplication.
func parsePercent(s string) (int64, error) {
	m, err := ledger.ParseMoney(s)
	if err != nil {
		return 0, err
	}
	return int64(m), nil
}

// percentOf computes pct (in hundredths of a percent) of amount, rounding half
// up. Rounding down would quietly favour the school on every discount.
func percentOf(amount ledger.Money, pct int64) ledger.Money {
	num := int64(amount) * pct
	const denom = 10000 // 100 percent, in hundredths
	q := num / denom
	if num%denom*2 >= denom {
		q++
	}
	return ledger.Money(q)
}

// group folds lines into terms, ordered the way a parent reads them.
func group(lines []DueLine) Demand {
	var d Demand

	byTerm := map[uuid.UUID]*TermDue{}
	var order []uuid.UUID
	for _, l := range lines {
		t, ok := byTerm[l.TermID]
		if !ok {
			t = &TermDue{
				TermID: l.TermID, TermName: l.TermName,
				Sequence: l.Sequence, DueDate: l.DueDate,
			}
			byTerm[l.TermID] = t
			order = append(order, l.TermID)
		}
		t.Lines = append(t.Lines, l)
		t.Gross += l.Gross
		t.Concession += l.Concession
		t.Net += l.Net
	}

	for _, id := range order {
		d.Terms = append(d.Terms, *byTerm[id])
	}
	sort.SliceStable(d.Terms, func(a, b int) bool {
		return d.Terms[a].Sequence < d.Terms[b].Sequence
	})
	for i := range d.Terms {
		sort.SliceStable(d.Terms[i].Lines, func(a, b int) bool {
			return d.Terms[i].Lines[a].HeadCode < d.Terms[i].Lines[b].HeadCode
		})
		d.Gross += d.Terms[i].Gross
		d.Concession += d.Terms[i].Concession
		d.Net += d.Terms[i].Net
	}
	return d
}
