package fees

import (
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/school-erp/backend/internal/modules/ledger"
)

// Reads and writes for invoicing and collection.
//
// Amounts cross this boundary as ::text and $n::numeric, never as a
// driver-decoded float — the same rule as everywhere else money is touched.

// ─── lookups ─────────────────────────────────────────────────────────────────

func (r *Repository) Term(ctx context.Context, tx pgx.Tx, id uuid.UUID) (*Term, error) {
	var t Term
	err := tx.QueryRow(ctx, `
		SELECT id, session_id, name, sequence, due_date::text, grace_until::text
		  FROM fee_terms WHERE id = $1`, id,
	).Scan(&t.ID, &t.SessionID, &t.Name, &t.Sequence, &t.DueDate, &t.GraceUntil)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &t, err
}

func (r *Repository) PaymentMode(ctx context.Context, tx pgx.Tx, id uuid.UUID, branchID *uuid.UUID) (*PaymentMode, error) {
	var m PaymentMode
	err := tx.QueryRow(ctx, `
		SELECT id, code, name, branch_id, account_code, requires_reference, is_online, is_active, sort_order
		  FROM payment_modes
		 WHERE id = $1
		   AND (branch_id IS NULL OR $2::uuid IS NULL OR branch_id = $2)`, id, branchID,
	).Scan(&m.ID, &m.Code, &m.Name, &m.BranchID, &m.AccountCode,
		&m.RequiresReference, &m.IsOnline, &m.IsActive, &m.SortOrder)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &m, err
}

// SessionName and BranchCode feed the {SESSION} and {BRANCH} receipt tokens.
func (r *Repository) SessionName(ctx context.Context, tx pgx.Tx, id uuid.UUID) (string, error) {
	var name string
	err := tx.QueryRow(ctx, `SELECT name FROM academic_sessions WHERE id = $1`, id).Scan(&name)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotFound
	}
	return name, err
}

func (r *Repository) BranchCode(ctx context.Context, tx pgx.Tx, id uuid.UUID) (string, error) {
	var code string
	err := tx.QueryRow(ctx, `SELECT code FROM branches WHERE id = $1`, id).Scan(&code)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotFound
	}
	return code, err
}

// StudentBranch is the branch a payment or invoice belongs to. Read from the
// student rather than taken from the caller, so a body cannot book a receipt
// against a branch the student is not in.
func (r *Repository) StudentBranch(ctx context.Context, tx pgx.Tx, studentID uuid.UUID, branchFilter *uuid.UUID) (uuid.UUID, string, string, error) {
	var (
		id          uuid.UUID
		name, admNo string
	)
	err := tx.QueryRow(ctx, `
		SELECT branch_id, trim(first_name || ' ' || COALESCE(last_name, '')), admission_no
		  FROM students
		 WHERE id = $1 AND status = 'active'
		   AND ($2::uuid IS NULL OR branch_id = $2)`, studentID, branchFilter,
	).Scan(&id, &name, &admNo)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, "", "", ErrNotFound
	}
	return id, name, admNo, err
}

// ─── invoicing ───────────────────────────────────────────────────────────────

// Billable is one student who may need an invoice for a term.
type Billable struct {
	AssignmentID  uuid.UUID
	EnrollmentID  uuid.UUID
	StudentID     uuid.UUID
	StudentName   string
	BranchID      uuid.UUID
	StructureID   uuid.UUID
	StructureName string
	IsPublished   bool
	AlreadyBilled bool
}

// Billables lists who a generation run would touch, narrowed by whatever scope
// the caller gave. Students with no fee assignment are simply absent — being
// unassigned is a fee-office task, not a billing error, and the count comes back
// separately so the office can see it.
func (r *Repository) Billables(ctx context.Context, tx pgx.Tx, sessionID, termID uuid.UUID,
	branchFilter, sectionID, classID, studentID *uuid.UUID) ([]Billable, error) {

	rows, err := tx.Query(ctx, `
		SELECT a.id, a.enrollment_id, e.student_id,
		       trim(s.first_name || ' ' || COALESCE(s.last_name, '')),
		       s.branch_id, a.structure_id, f.name, f.is_published,
		       EXISTS (SELECT 1 FROM fee_invoices i
		                WHERE i.assignment_id = a.id AND i.term_id = $2
		                  AND i.status = 'issued')
		  FROM fee_assignments a
		  JOIN student_enrollments e ON e.id = a.enrollment_id
		  JOIN students s   ON s.id = e.student_id
		  JOIN fee_structures f ON f.id = a.structure_id
		 WHERE e.session_id = $1
		   AND e.status = 'enrolled'
		   AND s.status  = 'active'
		   AND ($3::uuid IS NULL OR s.branch_id = $3)
		   AND ($4::uuid IS NULL OR e.section_id = $4)
		   AND ($5::uuid IS NULL OR e.class_id   = $5)
		   AND ($6::uuid IS NULL OR e.student_id = $6)
		 ORDER BY s.admission_no`,
		sessionID, termID, branchFilter, sectionID, classID, studentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Billable
	for rows.Next() {
		var b Billable
		if err := rows.Scan(&b.AssignmentID, &b.EnrollmentID, &b.StudentID, &b.StudentName,
			&b.BranchID, &b.StructureID, &b.StructureName, &b.IsPublished, &b.AlreadyBilled); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// CreateInvoice returns the issue date it actually stored as well as the id.
//
// The date is returned rather than assumed because the posting has to carry the
// same one. Postgres resolves current_date in the database's timezone and Go's
// time.Now() resolves in the server's; when those differ — a UTC container and
// an IST host — an invoice dated the 31st gets a ledger entry dated the 1st, and
// the month it lands in stops matching the document. Letting the row decide, and
// posting with what it decided, removes the second clock entirely.
func (r *Repository) CreateInvoice(ctx context.Context, tx pgx.Tx, inv Invoice, by *uuid.UUID) (uuid.UUID, string, error) {
	var (
		id     uuid.UUID
		issued string
	)
	err := tx.QueryRow(ctx, `
		INSERT INTO fee_invoices (
		    branch_id, student_id, session_id, assignment_id, enrollment_id,
		    term_id, term_name, term_sequence, issue_date, due_date,
		    gross, concession, net, created_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8,
		        COALESCE(NULLIF($9,'')::date, current_date), $10::date,
		        $11::numeric, $12::numeric, $13::numeric, $14)
		RETURNING id, issue_date::text`,
		inv.BranchID, inv.StudentID, inv.SessionID, inv.AssignmentID, inv.EnrollmentID,
		inv.TermID, inv.TermName, inv.Sequence, inv.IssueDate, inv.DueDate,
		inv.Gross.String(), inv.Concession.String(), inv.Net.String(), by,
	).Scan(&id, &issued)
	return id, issued, err
}

func (r *Repository) AddInvoiceLine(ctx context.Context, tx pgx.Tx, invoiceID uuid.UUID, l InvoiceLine) error {
	_, err := tx.Exec(ctx, `
		INSERT INTO fee_invoice_lines (invoice_id, fee_head_id, head_code, head_name,
		                               account_code, gross, concession, net)
		VALUES ($1, $2, $3, $4, $5, $6::numeric, $7::numeric, $8::numeric)`,
		invoiceID, l.FeeHeadID, l.HeadCode, l.HeadName, l.AccountCode,
		l.Gross.String(), l.Concession.String(), l.Net.String())
	return err
}

func (r *Repository) SetInvoiceTxn(ctx context.Context, tx pgx.Tx, invoiceID, txnID uuid.UUID) error {
	_, err := tx.Exec(ctx,
		`UPDATE fee_invoices SET ledger_txn_id = $2, updated_at = now() WHERE id = $1`, invoiceID, txnID)
	return err
}

func (r *Repository) CancelInvoice(ctx context.Context, tx pgx.Tx, invoiceID uuid.UUID, reason string) error {
	tag, err := tx.Exec(ctx, `
		UPDATE fee_invoices
		   SET status = 'cancelled', cancelled_reason = $2, updated_at = now()
		 WHERE id = $1 AND status = 'issued'`, invoiceID, reason)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// invoiceCols reads from the balances view so paid and outstanding are always
// derived from the allocations rather than from a column that can drift.
const invoiceCols = `
	b.invoice_id, b.branch_id, b.student_id, b.session_id, b.assignment_id, b.enrollment_id,
	b.term_id, b.term_name, b.term_sequence, b.issue_date::text, b.due_date::text,
	b.gross::text, b.concession::text, b.net::text, b.paid::text, b.outstanding::text,
	b.status, COALESCE(i.cancelled_reason, ''), i.ledger_txn_id, i.created_at,
	(b.status = 'issued' AND b.outstanding > 0 AND b.due_date < current_date),
	GREATEST(0, current_date - b.due_date)`

func scanInvoice(row pgx.Row) (*Invoice, error) {
	var (
		inv                                             Invoice
		gross, concession, net, paid, outstanding       string
		err                                             error
		overdue                                         bool
		daysPastDue                                     int
		issueDate, dueDate, status, cancelledReasonText string
	)
	err = row.Scan(&inv.ID, &inv.BranchID, &inv.StudentID, &inv.SessionID, &inv.AssignmentID,
		&inv.EnrollmentID, &inv.TermID, &inv.TermName, &inv.Sequence, &issueDate, &dueDate,
		&gross, &concession, &net, &paid, &outstanding,
		&status, &cancelledReasonText, &inv.LedgerTxnID, &inv.CreatedAt, &overdue, &daysPastDue)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}

	inv.IssueDate, inv.DueDate, inv.Status = issueDate, dueDate, status
	inv.CancelledReason = cancelledReasonText
	inv.IsOverdue, inv.DaysPastDue = overdue, daysPastDue
	if !overdue {
		inv.DaysPastDue = 0
	}
	for _, f := range []struct {
		src string
		dst *ledger.Money
	}{
		{gross, &inv.Gross}, {concession, &inv.Concession}, {net, &inv.Net},
		{paid, &inv.Paid}, {outstanding, &inv.Outstanding},
	} {
		if *f.dst, err = parse(f.src); err != nil {
			return nil, err
		}
	}
	return &inv, nil
}

func (r *Repository) GetInvoice(ctx context.Context, tx pgx.Tx, id uuid.UUID, branchFilter *uuid.UUID) (*Invoice, error) {
	inv, err := scanInvoice(tx.QueryRow(ctx, `
		SELECT `+invoiceCols+`
		  FROM fee_invoice_balances b
		  JOIN fee_invoices i ON i.id = b.invoice_id
		 WHERE b.invoice_id = $1 AND ($2::uuid IS NULL OR b.branch_id = $2)`, id, branchFilter))
	if err != nil {
		return nil, err
	}
	if inv.Lines, err = r.InvoiceLines(ctx, tx, id); err != nil {
		return nil, err
	}
	return inv, nil
}

func (r *Repository) InvoiceLines(ctx context.Context, tx pgx.Tx, invoiceID uuid.UUID) ([]InvoiceLine, error) {
	rows, err := tx.Query(ctx, `
		SELECT id, fee_head_id, head_code, head_name, account_code,
		       gross::text, concession::text, net::text
		  FROM fee_invoice_lines WHERE invoice_id = $1 ORDER BY head_code`, invoiceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []InvoiceLine
	for rows.Next() {
		var (
			l                     InvoiceLine
			gross, concession, nt string
		)
		if err := rows.Scan(&l.ID, &l.FeeHeadID, &l.HeadCode, &l.HeadName, &l.AccountCode,
			&gross, &concession, &nt); err != nil {
			return nil, err
		}
		if l.Gross, err = parse(gross); err != nil {
			return nil, err
		}
		if l.Concession, err = parse(concession); err != nil {
			return nil, err
		}
		if l.Net, err = parse(nt); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// StudentInvoices lists a student's bills for a session, newest term last —
// which is the order a passbook and a collection screen both want.
func (r *Repository) StudentInvoices(ctx context.Context, tx pgx.Tx, studentID, sessionID uuid.UUID) ([]Invoice, error) {
	rows, err := tx.Query(ctx, `
		SELECT `+invoiceCols+`
		  FROM fee_invoice_balances b
		  JOIN fee_invoices i ON i.id = b.invoice_id
		 WHERE b.student_id = $1 AND b.session_id = $2
		 ORDER BY b.term_sequence, b.due_date`, studentID, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Invoice
	for rows.Next() {
		inv, err := scanInvoice(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *inv)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		if out[i].Lines, err = r.InvoiceLines(ctx, tx, out[i].ID); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// Outstanding is what allocation works from: unpaid, uncancelled invoices only.
func (r *Repository) Outstanding(ctx context.Context, tx pgx.Tx, studentID, sessionID uuid.UUID) ([]Outstanding, error) {
	rows, err := tx.Query(ctx, `
		SELECT invoice_id, term_sequence, due_date::text, term_name, outstanding::text
		  FROM fee_invoice_balances
		 WHERE student_id = $1 AND session_id = $2
		   AND status = 'issued' AND outstanding > 0
		 ORDER BY term_sequence, due_date`, studentID, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Outstanding
	for rows.Next() {
		var (
			o       Outstanding
			balance string
		)
		if err := rows.Scan(&o.InvoiceID, &o.Sequence, &o.DueDate, &o.TermName, &balance); err != nil {
			return nil, err
		}
		if o.Balance, err = parse(balance); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

// ─── receipt numbering ───────────────────────────────────────────────────────

// NextReceiptSeq consumes one number from the branch's counter.
//
// UPDATE … RETURNING is what makes this safe: the row lock serialises two clerks
// collecting at the same instant, so the second waits rather than reading the
// same number. A SELECT-then-UPDATE would hand both of them receipt 42, and the
// unique index would fail the second one *after* the parent had paid.
func (r *Repository) NextReceiptSeq(ctx context.Context, tx pgx.Tx, branchID uuid.UUID) (int64, error) {
	var seq int64
	err := tx.QueryRow(ctx, `
		UPDATE fee_settings
		   SET receipt_next_seq = receipt_next_seq + 1, updated_at = now()
		 WHERE branch_id = $1
		 RETURNING receipt_next_seq - 1`, branchID).Scan(&seq)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrNotFound
	}
	return seq, err
}

// ─── payments ────────────────────────────────────────────────────────────────

// CreatePayment records the receipt.
//
// key is the idempotency key: empty at a counter, set by the online flow so a
// gateway redelivering the same webhook credits the money once. NULLIF keeps it
// NULL rather than ”, which matters because the unique index is partial and
// every counter payment would otherwise collide on the empty string.
// Like CreateInvoice, this returns the receipt date the row actually got, so the
// posting carries the same date the receipt shows.
func (r *Repository) CreatePayment(ctx context.Context, tx pgx.Tx, p Payment, key string, by *uuid.UUID) (uuid.UUID, string, error) {
	var (
		id   uuid.UUID
		date string
	)
	err := tx.QueryRow(ctx, `
		INSERT INTO fee_payments (
		    branch_id, student_id, session_id, enrollment_id,
		    receipt_no, receipt_date, payment_mode_id, mode_code, mode_name, account_code,
		    amount, reference, remarks, idempotency_key, collected_by)
		VALUES ($1, $2, $3, $4, $5,
		        COALESCE(NULLIF($6,'')::date, current_date),
		        $7, $8, $9, $10, $11::numeric,
		        NULLIF($12,''), NULLIF($13,''), NULLIF($14,''), $15)
		RETURNING id, receipt_date::text`,
		p.BranchID, p.StudentID, p.SessionID, p.EnrollmentID,
		p.ReceiptNo, p.ReceiptDate, p.PaymentModeID, p.ModeCode, p.ModeName, p.AccountCode,
		p.Amount.String(), p.Reference, p.Remarks, key, by,
	).Scan(&id, &date)
	return id, date, err
}

// PaymentByIdempotencyKey returns an already-recorded payment, so a retried
// request replays its receipt rather than issuing a second one.
func (r *Repository) PaymentByIdempotencyKey(ctx context.Context, tx pgx.Tx, key string) (*Payment, error) {
	var id uuid.UUID
	err := tx.QueryRow(ctx,
		`SELECT id FROM fee_payments WHERE idempotency_key = $1`, key).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return r.GetPayment(ctx, tx, id, nil)
}

func (r *Repository) AddAllocation(ctx context.Context, tx pgx.Tx, paymentID, invoiceID uuid.UUID, amount ledger.Money) error {
	_, err := tx.Exec(ctx, `
		INSERT INTO fee_payment_allocations (payment_id, invoice_id, amount)
		VALUES ($1, $2, $3::numeric)`, paymentID, invoiceID, amount.String())
	return err
}

func (r *Repository) SetPaymentTxn(ctx context.Context, tx pgx.Tx, paymentID, txnID uuid.UUID) error {
	_, err := tx.Exec(ctx,
		`UPDATE fee_payments SET ledger_txn_id = $2 WHERE id = $1`, paymentID, txnID)
	return err
}

func (r *Repository) CancelPayment(ctx context.Context, tx pgx.Tx, paymentID, reversalID uuid.UUID, reason string) error {
	tag, err := tx.Exec(ctx, `
		UPDATE fee_payments
		   SET status = 'cancelled', cancelled_reason = $3, cancelled_at = now(),
		       reversal_txn_id = $2
		 WHERE id = $1 AND status = 'posted'`, paymentID, reversalID, reason)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

const paymentCols = `
	p.id, p.branch_id, p.student_id,
	trim(s.first_name || ' ' || COALESCE(s.last_name, '')), s.admission_no,
	COALESCE(c.name, ''), p.session_id, p.enrollment_id,
	p.receipt_no, p.receipt_date::text,
	p.payment_mode_id, p.mode_code, p.mode_name, p.account_code,
	p.amount::text,
	COALESCE((SELECT SUM(a.amount) FROM fee_payment_allocations a WHERE a.payment_id = p.id), 0)::text,
	COALESCE(p.reference, ''), COALESCE(p.remarks, ''),
	p.status, COALESCE(p.cancelled_reason, ''), p.cancelled_at,
	p.ledger_txn_id, p.reversal_txn_id, p.created_at`

const paymentFrom = `
	  FROM fee_payments p
	  JOIN students s ON s.id = p.student_id
	  LEFT JOIN student_enrollments e ON e.id = p.enrollment_id
	  LEFT JOIN classes c ON c.id = e.class_id`

func scanPayment(row pgx.Row) (*Payment, error) {
	var (
		p                 Payment
		amount, allocated string
	)
	err := row.Scan(&p.ID, &p.BranchID, &p.StudentID, &p.StudentName, &p.AdmissionNo,
		&p.ClassName, &p.SessionID, &p.EnrollmentID,
		&p.ReceiptNo, &p.ReceiptDate,
		&p.PaymentModeID, &p.ModeCode, &p.ModeName, &p.AccountCode,
		&amount, &allocated, &p.Reference, &p.Remarks,
		&p.Status, &p.CancelledReason, &p.CancelledAt,
		&p.LedgerTxnID, &p.ReversalTxnID, &p.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if p.Amount, err = parse(amount); err != nil {
		return nil, err
	}
	if p.Allocated, err = parse(allocated); err != nil {
		return nil, err
	}
	// Derived rather than stored: advance is by definition what the allocations
	// did not account for, and storing it would let the two disagree.
	p.Advance = p.Amount - p.Allocated
	return &p, nil
}

func (r *Repository) GetPayment(ctx context.Context, tx pgx.Tx, id uuid.UUID, branchFilter *uuid.UUID) (*Payment, error) {
	p, err := scanPayment(tx.QueryRow(ctx, `
		SELECT `+paymentCols+paymentFrom+`
		 WHERE p.id = $1 AND ($2::uuid IS NULL OR p.branch_id = $2)`, id, branchFilter))
	if err != nil {
		return nil, err
	}
	if p.Allocations, err = r.Allocations(ctx, tx, id); err != nil {
		return nil, err
	}
	return p, nil
}

func (r *Repository) Allocations(ctx context.Context, tx pgx.Tx, paymentID uuid.UUID) ([]Allocation, error) {
	rows, err := tx.Query(ctx, `
		SELECT a.invoice_id, i.term_name, i.term_sequence, a.amount::text
		  FROM fee_payment_allocations a
		  JOIN fee_invoices i ON i.id = a.invoice_id
		 WHERE a.payment_id = $1
		 ORDER BY i.term_sequence`, paymentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Allocation
	for rows.Next() {
		var (
			a      Allocation
			amount string
		)
		if err := rows.Scan(&a.InvoiceID, &a.TermName, &a.Sequence, &amount); err != nil {
			return nil, err
		}
		if a.Amount, err = parse(amount); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (r *Repository) StudentPayments(ctx context.Context, tx pgx.Tx, studentID, sessionID uuid.UUID) ([]Payment, error) {
	rows, err := tx.Query(ctx, `
		SELECT `+paymentCols+paymentFrom+`
		 WHERE p.student_id = $1 AND p.session_id = $2
		 ORDER BY p.receipt_date DESC, p.created_at DESC`, studentID, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Payment
	for rows.Next() {
		p, err := scanPayment(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *p)
	}
	return out, rows.Err()
}

// ─── the day book ────────────────────────────────────────────────────────────

// DayBook is the counter's end-of-day reconciliation: cash in the drawer against
// receipts issued, split by mode because that is how it is actually counted.
func (r *Repository) DayBook(ctx context.Context, tx pgx.Tx, branchID uuid.UUID, date string) (*DayBook, error) {
	db := DayBook{Date: date, BranchID: branchID}

	rows, err := tx.Query(ctx, `
		SELECT `+paymentCols+paymentFrom+`
		 WHERE p.branch_id = $1
		   AND p.receipt_date = COALESCE(NULLIF($2,'')::date, current_date)
		   AND p.status = 'posted'
		 ORDER BY p.created_at`, branchID, date)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	byMode := map[string]*DayBookMode{}
	var order []string
	for rows.Next() {
		p, err := scanPayment(rows)
		if err != nil {
			return nil, err
		}
		db.Payments = append(db.Payments, *p)
		db.Total += p.Amount
		db.Count++

		m, ok := byMode[p.ModeCode]
		if !ok {
			m = &DayBookMode{ModeCode: p.ModeCode, ModeName: p.ModeName}
			byMode[p.ModeCode] = m
			order = append(order, p.ModeCode)
		}
		m.Count++
		m.Total += p.Amount
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, code := range order {
		db.Modes = append(db.Modes, *byMode[code])
	}
	if db.Date == "" {
		if err := tx.QueryRow(ctx, `SELECT current_date::text`).Scan(&db.Date); err != nil {
			return nil, err
		}
	}
	return &db, nil
}

// ─── the passbook ────────────────────────────────────────────────────────────

// PassbookEntries reads a student's account straight out of the ledger.
//
// Not out of fee_invoices and fee_payments merged together — out of
// ledger_entries. That is the whole point of stage 2: the passbook, the dues
// report and Money Map are three views of one table, so they cannot disagree.
// If a future module moves money for a student without posting, it will be
// missing here, and that absence is the bug rather than a reconciliation task.
//
// Two accounts matter to a parent: Fee Receivable (what was billed and what was
// paid off it) and Fee in Advance (money held against future terms). Both are
// read debit-positive, so the running total reads as "what is still owed" and an
// advance shows as a negative balance — which is exactly what it is.
func (r *Repository) PassbookEntries(ctx context.Context, tx pgx.Tx, studentID uuid.UUID) ([]PassbookEntry, error) {
	rows, err := tx.Query(ctx, `
		SELECT e.entry_date::text,
		       COALESCE(NULLIF(e.narration, ''), t.narration),
		       t.ref_type, t.ref_id,
		       COALESCE(p.receipt_no, ''),
		       e.debit::text, e.credit::text
		  FROM ledger_entries e
		  JOIN ledger_transactions t ON t.id = e.transaction_id
		  JOIN ledger_accounts a     ON a.id = e.account_id
		  LEFT JOIN fee_payments p   ON p.id = t.ref_id AND t.ref_type = 'fee_payment'
		 WHERE e.student_id = $1
		   AND a.code IN ($2, $3)
		 ORDER BY e.entry_date, e.created_at`,
		studentID, ledger.AccFeeReceivable, ledger.AccFeeInAdvance)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var (
		out     []PassbookEntry
		balance ledger.Money
	)
	for rows.Next() {
		var (
			pe            PassbookEntry
			debit, credit string
		)
		if err := rows.Scan(&pe.Date, &pe.Description, &pe.RefType, &pe.RefID,
			&pe.ReceiptNo, &debit, &credit); err != nil {
			return nil, err
		}
		if pe.Charge, err = parse(debit); err != nil {
			return nil, err
		}
		if pe.Credit, err = parse(credit); err != nil {
			return nil, err
		}
		balance += pe.Charge - pe.Credit
		pe.Balance = balance
		out = append(out, pe)
	}
	return out, rows.Err()
}

// ─── the dues register ───────────────────────────────────────────────────────

// Dues is the report a school actually runs: who is behind, by how much, and for
// how long. Aggregated per student rather than per invoice, because the office
// calls a parent about a child, not about an instalment.
func (r *Repository) Dues(ctx context.Context, tx pgx.Tx, f DuesFilter) (*DuesReport, error) {
	if f.Limit <= 0 || f.Limit > 500 {
		f.Limit = 100
	}

	const from = `
		  FROM fee_invoice_balances b
		  JOIN students s ON s.id = b.student_id
		  LEFT JOIN student_enrollments e ON e.id = b.enrollment_id
		  LEFT JOIN classes  c ON c.id = e.class_id
		  LEFT JOIN sections sec ON sec.id = e.section_id
		 WHERE b.status = 'issued'
		   AND b.outstanding > 0
		   AND ($1::uuid IS NULL OR b.session_id = $1)
		   AND ($2::uuid IS NULL OR b.branch_id  = $2)
		   AND ($3::uuid IS NULL OR e.class_id   = $3)
		   AND ($4::uuid IS NULL OR e.section_id = $4)
		   AND ($5::uuid IS NULL OR b.term_id    = $5)
		   AND (NOT $6 OR b.due_date < current_date)`

	args := []any{f.SessionID, f.BranchID, f.ClassID, f.SectionID, f.TermID, f.OverdueOnly}

	rep := &DuesReport{}
	var billed, paid, outstanding string
	if err := tx.QueryRow(ctx, `
		SELECT COUNT(DISTINCT b.student_id),
		       COALESCE(SUM(b.net), 0)::text,
		       COALESCE(SUM(b.paid), 0)::text,
		       COALESCE(SUM(b.outstanding), 0)::text`+from, args...,
	).Scan(&rep.Total, &billed, &paid, &outstanding); err != nil {
		return nil, err
	}
	var err error
	if rep.Billed, err = parse(billed); err != nil {
		return nil, err
	}
	if rep.Paid, err = parse(paid); err != nil {
		return nil, err
	}
	if rep.Outstanding, err = parse(outstanding); err != nil {
		return nil, err
	}

	rows, err := tx.Query(ctx, `
		SELECT b.student_id,
		       trim(s.first_name || ' ' || COALESCE(s.last_name, '')),
		       s.admission_no, COALESCE(c.name, ''), COALESCE(sec.name, ''),
		       COALESCE((SELECT g.phone FROM guardians g
		                  WHERE g.student_id = s.id AND g.phone IS NOT NULL
		                  ORDER BY g.is_primary DESC LIMIT 1), ''),
		       SUM(b.net)::text, SUM(b.paid)::text, SUM(b.outstanding)::text,
		       MIN(b.due_date)::text,
		       GREATEST(0, current_date - MIN(b.due_date))`+from+`
		 GROUP BY b.student_id, s.first_name, s.last_name, s.admission_no, c.name, sec.name, s.id
		 ORDER BY MIN(b.due_date), s.admission_no
		 LIMIT $7 OFFSET $8`, append(args, f.Limit, f.Offset)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	for rows.Next() {
		var (
			d                          DuesRow
			rowBilled, rowPaid, rowOut string
		)
		if err := rows.Scan(&d.StudentID, &d.StudentName, &d.AdmissionNo, &d.ClassName,
			&d.SectionName, &d.GuardianPh, &rowBilled, &rowPaid, &rowOut,
			&d.OldestDue, &d.DaysPastDue); err != nil {
			return nil, err
		}
		if d.Billed, err = parse(rowBilled); err != nil {
			return nil, err
		}
		if d.Paid, err = parse(rowPaid); err != nil {
			return nil, err
		}
		if d.Outstanding, err = parse(rowOut); err != nil {
			return nil, err
		}
		rep.Rows = append(rep.Rows, d)
	}
	return rep, rows.Err()
}

// isDuplicateKey reads a constraint violation without importing pgconn at every
// call site.
func isDuplicateKey(err error) bool {
	return err != nil && strings.Contains(err.Error(), "duplicate key")
}
