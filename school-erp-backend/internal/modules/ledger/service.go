package ledger

import (
	"context"
	"fmt"
	"net/http"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/school-erp/backend/internal/httpx"
)

type Service struct{ repo *Repository }

func NewService(r *Repository) *Service { return &Service{repo: r} }

// Post writes one balanced transaction and returns its id.
//
// This is the only way anything in the product is allowed to move money. Fee
// invoicing, collection, refunds, concessions, expenses and payroll all arrive
// here; none of them writes ledger_entries directly. That is what keeps the
// seven financial modules views over one table rather than seven ledgers that
// disagree.
func (s *Service) Post(ctx context.Context, tx pgx.Tx, p Posting) (uuid.UUID, error) {
	if err := ValidatePosting(p); err != nil {
		return uuid.Nil, httpx.Invalid("This posting is not valid: "+err.Error(), nil)
	}

	codes := make([]string, 0, len(p.Lines))
	seen := make(map[string]struct{}, len(p.Lines))
	for _, l := range p.Lines {
		if _, dup := seen[l.AccountCode]; !dup {
			seen[l.AccountCode] = struct{}{}
			codes = append(codes, l.AccountCode)
		}
	}

	accounts, err := s.repo.AccountsByCode(ctx, tx, codes)
	if err != nil {
		return uuid.Nil, err
	}
	for _, code := range codes {
		acc, ok := accounts[code]
		if !ok {
			return uuid.Nil, httpx.Invalid(
				fmt.Sprintf("No ledger account with code %q", code), nil)
		}
		// An inactive account is one the school has retired. Posting to it would
		// produce a balance on an account nobody looks at any more.
		if !acc.IsActive {
			return uuid.Nil, httpx.Invalid(
				fmt.Sprintf("Ledger account %s (%s) is not active", acc.Code, acc.Name), nil)
		}
	}

	txID, err := s.repo.CreateTransaction(ctx, tx, p, nil)
	if err != nil {
		return uuid.Nil, err
	}
	for _, l := range p.Lines {
		if err := s.repo.AddEntry(ctx, tx, txID, accounts[l.AccountCode].ID, l); err != nil {
			return uuid.Nil, err
		}
	}
	return txID, nil
}

var ErrAlreadyReversed = httpx.NewError(http.StatusConflict, "already_reversed",
	"This transaction has already been reversed")

// Reverse posts the mirror image of an existing transaction.
//
// This is the only correction mechanism there is. ledger_entries rejects UPDATE
// and DELETE at the database level, so a mistake cannot be edited away — both
// the error and its correction stay on the record. That is the difference
// between an accounting system and a spreadsheet: not that mistakes do not
// happen, but that they cannot be made to disappear from a receipt a parent
// already holds a printout of.
func (s *Service) Reverse(ctx context.Context, tx pgx.Tx, txID uuid.UUID,
	narration string, by *uuid.UUID) (uuid.UUID, error) {

	original, err := s.repo.GetTransaction(ctx, tx, txID)
	if err == ErrNotFound {
		return uuid.Nil, httpx.ErrNotFound
	}
	if err != nil {
		return uuid.Nil, err
	}

	// Checked here as well as by the unique index, so the caller gets a clear
	// 409 rather than a constraint name.
	reversed, err := s.repo.AlreadyReversed(ctx, tx, txID)
	if err != nil {
		return uuid.Nil, err
	}
	if reversed {
		return uuid.Nil, ErrAlreadyReversed
	}

	if narration == "" {
		narration = "Reversal of: " + original.Narration
	}

	rev := Posting{
		BranchID:  original.BranchID,
		RefType:   RefReversal,
		RefID:     &original.ID,
		Narration: narration,
		CreatedBy: by,
	}
	// Debits become credits and credits become debits. The reversal is dated
	// today rather than back-dated to the original: a correction made in August
	// to a July mistake happened in August, and back-dating it would silently
	// change a period that may already have been reported on.
	for _, e := range original.Entries {
		rev.Lines = append(rev.Lines, Line{
			AccountCode: e.AccountCode,
			Debit:       e.Credit,
			Credit:      e.Debit,
			StudentID:   e.StudentID,
			Narration:   e.Narration,
		})
	}

	if err := ValidatePosting(rev); err != nil {
		// Only reachable if the original was somehow unbalanced, which the
		// database should have made impossible. Worth saying loudly.
		return uuid.Nil, fmt.Errorf("refusing to post an unbalanced reversal of %s: %w", txID, err)
	}

	accounts, err := s.repo.AccountsByCode(ctx, tx, accountCodes(rev.Lines))
	if err != nil {
		return uuid.Nil, err
	}

	revID, err := s.repo.CreateTransaction(ctx, tx, rev, &original.ID)
	if err != nil {
		return uuid.Nil, err
	}
	for _, l := range rev.Lines {
		if err := s.repo.AddEntry(ctx, tx, revID, accounts[l.AccountCode].ID, l); err != nil {
			return uuid.Nil, err
		}
	}
	return revID, nil
}

func accountCodes(lines []Line) []string {
	seen := make(map[string]struct{}, len(lines))
	out := make([]string, 0, len(lines))
	for _, l := range lines {
		if _, dup := seen[l.AccountCode]; dup {
			continue
		}
		seen[l.AccountCode] = struct{}{}
		out = append(out, l.AccountCode)
	}
	return out
}

func (s *Service) Get(ctx context.Context, tx pgx.Tx, id uuid.UUID) (*Transaction, error) {
	t, err := s.repo.GetTransaction(ctx, tx, id)
	if err == ErrNotFound {
		return nil, httpx.ErrNotFound
	}
	return t, err
}

func (s *Service) Accounts(ctx context.Context, tx pgx.Tx) ([]Account, error) {
	return s.repo.ListAccounts(ctx, tx)
}
