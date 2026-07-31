package ledger

import (
	"errors"
	"fmt"
)

// The rules a posting must satisfy. Each is also enforced in the database — see
// tenant/000010 — so these are not the guarantee. They exist so a caller gets
// "credits exceed debits by ₹50.00" at the call site instead of a deferred
// constraint violation at COMMIT, by which point the failing statement is long
// gone and the error names a trigger rather than a mistake.
var (
	ErrNoLines       = errors.New("a posting needs at least two lines")
	ErrUnbalanced    = errors.New("debits and credits must be equal")
	ErrLineBothSides = errors.New("a line cannot be both a debit and a credit")
	ErrLineNoSide    = errors.New("a line must be either a debit or a credit")
	ErrNegative      = errors.New("amounts cannot be negative")
	ErrNoAccount     = errors.New("every line needs an account code")
	ErrNoBranch      = errors.New("a posting needs a branch")
	ErrNoRefType     = errors.New("a posting needs a ref_type")
)

// ValidatePosting checks a posting without touching the database.
//
// Pure, so the rules that matter most are testable without a Postgres instance,
// and so this file can be read as the definition of "a valid posting".
func ValidatePosting(p Posting) error {
	if p.BranchID.String() == "00000000-0000-0000-0000-000000000000" {
		return ErrNoBranch
	}
	if p.RefType == "" {
		return ErrNoRefType
	}

	// Double entry: money always moves between at least two places. One line is
	// not a posting with a missing half — it is a statement that value appeared
	// from nowhere.
	if len(p.Lines) < 2 {
		return ErrNoLines
	}

	for i, l := range p.Lines {
		if l.AccountCode == "" {
			return fmt.Errorf("line %d: %w", i+1, ErrNoAccount)
		}
		if l.Debit.IsNegative() || l.Credit.IsNegative() {
			// A negative debit is a credit written the wrong way round. Allowing
			// it means the same posting can be expressed four ways and no report
			// can trust SUM(debit) to mean what it says.
			return fmt.Errorf("line %d: %w", i+1, ErrNegative)
		}
		switch {
		case l.Debit.IsPositive() && l.Credit.IsPositive():
			return fmt.Errorf("line %d: %w", i+1, ErrLineBothSides)
		case l.Debit.IsZero() && l.Credit.IsZero():
			return fmt.Errorf("line %d: %w", i+1, ErrLineNoSide)
		}
	}

	debit, credit := p.Totals()
	if debit != credit {
		return fmt.Errorf("%w: debits %s, credits %s (out by %s)",
			ErrUnbalanced, debit, credit, (debit - credit).Abs())
	}
	return nil
}
