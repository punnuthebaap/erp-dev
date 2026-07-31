package ledger

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

var ErrNotFound = errors.New("not found")

// Repository takes a pgx.Tx, never a pool, like every other repository here.
// For the ledger that is not just convention: a posting's lines must be written
// in the same transaction as its header or the balance trigger fires against a
// half-written transaction.
type Repository struct{}

func NewRepository() *Repository { return &Repository{} }

// Amounts cross this boundary as text. numeric(14,2) decoded by the driver into
// a float would undo everything Money exists for, so every read casts ::text and
// every write passes a string and casts ::numeric.
const entryCols = `
	e.id, e.account_id, a.code, a.name, e.debit::text, e.credit::text,
	e.student_id, coalesce(e.narration, ''), e.entry_date::text`

func (r *Repository) AccountsByCode(ctx context.Context, tx pgx.Tx, codes []string) (map[string]Account, error) {
	rows, err := tx.Query(ctx, `
		SELECT id, code, name, type, normal_balance, is_system, is_active
		  FROM ledger_accounts WHERE code = ANY($1::text[])`, codes)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make(map[string]Account, len(codes))
	for rows.Next() {
		var a Account
		if err := rows.Scan(&a.ID, &a.Code, &a.Name, &a.Type, &a.NormalBalance, &a.IsSystem, &a.IsActive); err != nil {
			return nil, err
		}
		out[a.Code] = a
	}
	return out, rows.Err()
}

func (r *Repository) ListAccounts(ctx context.Context, tx pgx.Tx) ([]Account, error) {
	rows, err := tx.Query(ctx, `
		SELECT id, code, name, type, normal_balance, is_system, is_active
		  FROM ledger_accounts ORDER BY code`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Account
	for rows.Next() {
		var a Account
		if err := rows.Scan(&a.ID, &a.Code, &a.Name, &a.Type, &a.NormalBalance, &a.IsSystem, &a.IsActive); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// CreateTransaction writes the posting header.
//
// An unset date falls back to the DATABASE's current_date, not to Go's
// time.Now(). Those are not the same day: the API server and Postgres routinely
// run in different timezones — a UTC container under an IST host — and the gap
// is up to five and a half hours wide. Every other date in the product
// (fee_invoices.issue_date, fee_payments.receipt_date) defaults in SQL, so
// deriving this one in Go was enough to date a receipt the 31st and its ledger
// entry the 1st, filing the money in a month the document disagrees with.
// One clock, and it is the one the rest of the row already uses.
func (r *Repository) CreateTransaction(ctx context.Context, tx pgx.Tx, p Posting, reverses *uuid.UUID) (uuid.UUID, error) {
	var date *string
	if !p.Date.IsZero() {
		d := p.Date.Format("2006-01-02")
		date = &d
	}
	var id uuid.UUID
	err := tx.QueryRow(ctx, `
		INSERT INTO ledger_transactions
		    (branch_id, entry_date, ref_type, ref_id, narration, reverses_id, created_by)
		VALUES ($1, COALESCE($2::date, current_date), $3, $4, $5, $6, $7)
		RETURNING id`,
		p.BranchID, date, p.RefType, p.RefID, p.Narration, reverses, p.CreatedBy,
	).Scan(&id)
	return id, err
}

// AddEntry writes one line. branch_id and entry_date are deliberately not passed:
// a trigger copies them from the header so the denormalised copy cannot drift.
func (r *Repository) AddEntry(ctx context.Context, tx pgx.Tx, txID, accountID uuid.UUID, l Line) error {
	_, err := tx.Exec(ctx, `
		INSERT INTO ledger_entries
		    (transaction_id, account_id, branch_id, entry_date, debit, credit, student_id, narration)
		VALUES ($1, $2,
		        (SELECT branch_id FROM ledger_transactions WHERE id = $1),
		        (SELECT entry_date FROM ledger_transactions WHERE id = $1),
		        $3::numeric, $4::numeric, $5, NULLIF($6, ''))`,
		txID, accountID, l.Debit.String(), l.Credit.String(), l.StudentID, l.Narration)
	return err
}

func (r *Repository) GetTransaction(ctx context.Context, tx pgx.Tx, id uuid.UUID) (*Transaction, error) {
	var t Transaction
	err := tx.QueryRow(ctx, `
		SELECT id, branch_id, entry_date::text, ref_type, ref_id, narration, reverses_id, created_at
		  FROM ledger_transactions WHERE id = $1`, id,
	).Scan(&t.ID, &t.BranchID, &t.EntryDate, &t.RefType, &t.RefID, &t.Narration, &t.ReversesID, &t.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}

	entries, err := r.entriesFor(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	t.Entries = entries
	return &t, nil
}

func (r *Repository) entriesFor(ctx context.Context, tx pgx.Tx, txID uuid.UUID) ([]Entry, error) {
	rows, err := tx.Query(ctx, `
		SELECT `+entryCols+`
		  FROM ledger_entries e JOIN ledger_accounts a ON a.id = e.account_id
		 WHERE e.transaction_id = $1
		 ORDER BY e.debit DESC, a.code`, txID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanEntries(rows)
}

func scanEntries(rows pgx.Rows) ([]Entry, error) {
	var out []Entry
	for rows.Next() {
		var (
			e             Entry
			debit, credit string
		)
		if err := rows.Scan(&e.ID, &e.AccountID, &e.AccountCode, &e.AccountName,
			&debit, &credit, &e.StudentID, &e.Narration, &e.EntryDate); err != nil {
			return nil, err
		}
		var err error
		if e.Debit, err = ParseMoney(debit); err != nil {
			return nil, fmt.Errorf("entry %s debit %q: %w", e.ID, debit, err)
		}
		if e.Credit, err = ParseMoney(credit); err != nil {
			return nil, fmt.Errorf("entry %s credit %q: %w", e.ID, credit, err)
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// AlreadyReversed reports whether a transaction has a reversal. The unique index
// enforces it too; checking first turns a constraint violation into a clear
// "this has already been reversed".
func (r *Repository) AlreadyReversed(ctx context.Context, tx pgx.Tx, id uuid.UUID) (bool, error) {
	var exists bool
	err := tx.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM ledger_transactions WHERE reverses_id = $1)`, id).Scan(&exists)
	return exists, err
}

// AccountBalance is the signed balance of one account, optionally within a
// branch and a date range. Summing in Postgres rather than in Go keeps the
// arithmetic in numeric all the way through.
func (r *Repository) AccountBalance(ctx context.Context, tx pgx.Tx, accountID uuid.UUID,
	branchID *uuid.UUID, from, to string) (Money, error) {

	var debit, credit string
	err := tx.QueryRow(ctx, `
		SELECT COALESCE(SUM(e.debit), 0)::text, COALESCE(SUM(e.credit), 0)::text
		  FROM ledger_entries e
		 WHERE e.account_id = $1
		   AND ($2::uuid IS NULL OR e.branch_id = $2)
		   AND ($3::date  IS NULL OR e.entry_date >= $3)
		   AND ($4::date  IS NULL OR e.entry_date <= $4)`,
		accountID, branchID, nullIfEmpty(from), nullIfEmpty(to),
	).Scan(&debit, &credit)
	if err != nil {
		return 0, err
	}

	d, err := ParseMoney(debit)
	if err != nil {
		return 0, err
	}
	c, err := ParseMoney(credit)
	if err != nil {
		return 0, err
	}

	var normal string
	if err := tx.QueryRow(ctx,
		`SELECT normal_balance FROM ledger_accounts WHERE id = $1`, accountID).Scan(&normal); err != nil {
		return 0, err
	}
	return Account{NormalBalance: normal}.Signed(d, c), nil
}

func nullIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}
