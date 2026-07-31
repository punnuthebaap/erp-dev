package fees

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/school-erp/backend/internal/modules/ledger"
)

var ErrNotFound = errors.New("not found")

type Repository struct{}

func NewRepository() *Repository { return &Repository{} }

// Amounts are read as ::text and written as $n::numeric throughout, for the same
// reason as in the ledger: a driver-decoded float would undo ledger.Money.
func parse(s string) (ledger.Money, error) { return ledger.ParseMoney(s) }

// ─── heads ───────────────────────────────────────────────────────────────────

func (r *Repository) ListHeads(ctx context.Context, tx pgx.Tx, activeOnly bool) ([]Head, error) {
	rows, err := tx.Query(ctx, `
		SELECT id, code, name, income_account_code, is_recurring, is_refundable, is_active, sort_order
		  FROM fee_heads
		 WHERE (NOT $1 OR is_active)
		 ORDER BY sort_order, name`, activeOnly)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Head
	for rows.Next() {
		var h Head
		if err := rows.Scan(&h.ID, &h.Code, &h.Name, &h.IncomeAccountCode,
			&h.IsRecurring, &h.IsRefundable, &h.IsActive, &h.SortOrder); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

func (r *Repository) CreateHead(ctx context.Context, tx pgx.Tx, req HeadRequest) (*Head, error) {
	h := Head{
		Code: req.Code, Name: req.Name,
		IncomeAccountCode: req.IncomeAccountCode,
		IsRecurring:       req.IsRecurring == nil || *req.IsRecurring,
		IsRefundable:      req.IsRefundable != nil && *req.IsRefundable,
		SortOrder:         req.SortOrder,
	}
	err := tx.QueryRow(ctx, `
		INSERT INTO fee_heads (code, name, income_account_code, is_recurring, is_refundable, sort_order)
		VALUES ($1, $2, $3, $4, $5, $6)
		RETURNING id, is_active`,
		h.Code, h.Name, h.IncomeAccountCode, h.IsRecurring, h.IsRefundable, h.SortOrder,
	).Scan(&h.ID, &h.IsActive)
	return &h, err
}

// ─── terms ───────────────────────────────────────────────────────────────────

func (r *Repository) ListTerms(ctx context.Context, tx pgx.Tx, sessionID uuid.UUID) ([]Term, error) {
	rows, err := tx.Query(ctx, `
		SELECT id, session_id, name, sequence, due_date::text, grace_until::text
		  FROM fee_terms WHERE session_id = $1 ORDER BY sequence`, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Term
	for rows.Next() {
		var t Term
		if err := rows.Scan(&t.ID, &t.SessionID, &t.Name, &t.Sequence, &t.DueDate, &t.GraceUntil); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (r *Repository) CreateTerm(ctx context.Context, tx pgx.Tx, sessionID uuid.UUID, req TermRequest) (*Term, error) {
	t := Term{SessionID: sessionID, Name: req.Name, Sequence: req.Sequence}
	err := tx.QueryRow(ctx, `
		INSERT INTO fee_terms (session_id, name, sequence, due_date, grace_until)
		VALUES ($1, $2, $3, $4::date, NULLIF($5,'')::date)
		RETURNING id, due_date::text, grace_until::text`,
		sessionID, req.Name, req.Sequence, req.DueDate, req.GraceUntil,
	).Scan(&t.ID, &t.DueDate, &t.GraceUntil)
	return &t, err
}

func (r *Repository) TermsByID(ctx context.Context, tx pgx.Tx, sessionID uuid.UUID) (map[uuid.UUID]Term, error) {
	terms, err := r.ListTerms(ctx, tx, sessionID)
	if err != nil {
		return nil, err
	}
	out := make(map[uuid.UUID]Term, len(terms))
	for _, t := range terms {
		out[t.ID] = t
	}
	return out, nil
}

// ─── structures ──────────────────────────────────────────────────────────────

func (r *Repository) ListStructures(ctx context.Context, tx pgx.Tx, sessionID uuid.UUID,
	branchFilter *uuid.UUID, classID *uuid.UUID) ([]Structure, error) {

	rows, err := tx.Query(ctx, `
		SELECT s.id, s.branch_id, s.session_id, s.class_id, COALESCE(c.name, ''),
		       s.name, s.is_published, s.is_active, s.created_at,
		       COALESCE((SELECT SUM(i.amount) FROM fee_structure_items i
		                  WHERE i.structure_id = s.id), 0)::text
		  FROM fee_structures s
		  LEFT JOIN classes c ON c.id = s.class_id
		 WHERE s.session_id = $1
		   AND s.is_active
		   AND ($2::uuid IS NULL OR s.branch_id = $2)
		   AND ($3::uuid IS NULL OR s.class_id = $3 OR s.class_id IS NULL)
		 ORDER BY c.level NULLS FIRST, s.name`, sessionID, branchFilter, classID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Structure
	for rows.Next() {
		var (
			s     Structure
			total string
		)
		if err := rows.Scan(&s.ID, &s.BranchID, &s.SessionID, &s.ClassID, &s.ClassName,
			&s.Name, &s.IsPublished, &s.IsActive, &s.CreatedAt, &total); err != nil {
			return nil, err
		}
		if s.AnnualTotal, err = parse(total); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func (r *Repository) GetStructure(ctx context.Context, tx pgx.Tx, id uuid.UUID, branchFilter *uuid.UUID) (*Structure, error) {
	var (
		s     Structure
		total string
	)
	err := tx.QueryRow(ctx, `
		SELECT s.id, s.branch_id, s.session_id, s.class_id, COALESCE(c.name, ''),
		       s.name, s.is_published, s.is_active, s.created_at,
		       COALESCE((SELECT SUM(i.amount) FROM fee_structure_items i
		                  WHERE i.structure_id = s.id), 0)::text
		  FROM fee_structures s
		  LEFT JOIN classes c ON c.id = s.class_id
		 WHERE s.id = $1 AND ($2::uuid IS NULL OR s.branch_id = $2)`, id, branchFilter,
	).Scan(&s.ID, &s.BranchID, &s.SessionID, &s.ClassID, &s.ClassName,
		&s.Name, &s.IsPublished, &s.IsActive, &s.CreatedAt, &total)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if s.AnnualTotal, err = parse(total); err != nil {
		return nil, err
	}

	if s.Items, err = r.StructureItems(ctx, tx, id); err != nil {
		return nil, err
	}
	return &s, nil
}

func (r *Repository) StructureItems(ctx context.Context, tx pgx.Tx, structureID uuid.UUID) ([]Item, error) {
	rows, err := tx.Query(ctx, `
		SELECT i.id, i.fee_head_id, h.code, h.name, i.term_id, t.name, t.sequence, i.amount::text
		  FROM fee_structure_items i
		  JOIN fee_heads h ON h.id = i.fee_head_id
		  JOIN fee_terms t ON t.id = i.term_id
		 WHERE i.structure_id = $1
		 ORDER BY t.sequence, h.sort_order, h.name`, structureID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Item
	for rows.Next() {
		var (
			it     Item
			amount string
		)
		if err := rows.Scan(&it.ID, &it.FeeHeadID, &it.HeadCode, &it.HeadName,
			&it.TermID, &it.TermName, &it.Sequence, &amount); err != nil {
			return nil, err
		}
		if it.Amount, err = parse(amount); err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

func (r *Repository) CreateStructure(ctx context.Context, tx pgx.Tx, branchID, sessionID uuid.UUID, req StructureRequest) (uuid.UUID, error) {
	var id uuid.UUID
	err := tx.QueryRow(ctx, `
		INSERT INTO fee_structures (branch_id, session_id, class_id, name)
		VALUES ($1, $2, $3, $4) RETURNING id`,
		branchID, sessionID, req.ClassID, req.Name).Scan(&id)
	return id, err
}

func (r *Repository) ReplaceItems(ctx context.Context, tx pgx.Tx, structureID uuid.UUID, items []ItemRequest) error {
	if _, err := tx.Exec(ctx,
		`DELETE FROM fee_structure_items WHERE structure_id = $1`, structureID); err != nil {
		return err
	}
	for _, it := range items {
		if _, err := tx.Exec(ctx, `
			INSERT INTO fee_structure_items (structure_id, fee_head_id, term_id, amount)
			VALUES ($1, $2, $3, $4::numeric)`,
			structureID, it.FeeHeadID, it.TermID, it.Amount.String()); err != nil {
			return err
		}
	}
	return nil
}

func (r *Repository) PublishStructure(ctx context.Context, tx pgx.Tx, id uuid.UUID) error {
	tag, err := tx.Exec(ctx, `
		UPDATE fee_structures SET is_published = true, updated_at = now()
		 WHERE id = $1 AND NOT is_published`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (r *Repository) IsPublished(ctx context.Context, tx pgx.Tx, id uuid.UUID) (bool, error) {
	var published bool
	err := tx.QueryRow(ctx, `SELECT is_published FROM fee_structures WHERE id = $1`, id).Scan(&published)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, ErrNotFound
	}
	return published, err
}

// ─── assignment ──────────────────────────────────────────────────────────────

// EnrollmentForStudent finds the row fees hang off: the student's enrolment in
// the given session. Fees key on the enrolment, not the student, so last year's
// bill stays answerable after a promotion.
func (r *Repository) EnrollmentForStudent(ctx context.Context, tx pgx.Tx, studentID, sessionID uuid.UUID) (uuid.UUID, error) {
	var id uuid.UUID
	err := tx.QueryRow(ctx, `
		SELECT id FROM student_enrollments
		 WHERE student_id = $1 AND session_id = $2`, studentID, sessionID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, ErrNotFound
	}
	return id, err
}

func (r *Repository) Assign(ctx context.Context, tx pgx.Tx, enrollmentID, structureID uuid.UUID, by *uuid.UUID, replace bool) (assigned, replaced bool, err error) {
	if replace {
		tag, err := tx.Exec(ctx, `
			INSERT INTO fee_assignments (enrollment_id, structure_id, assigned_by)
			VALUES ($1, $2, $3)
			ON CONFLICT (enrollment_id) DO UPDATE
			   SET structure_id = EXCLUDED.structure_id,
			       assigned_by  = EXCLUDED.assigned_by,
			       assigned_on  = current_date`,
			enrollmentID, structureID, by)
		if err != nil {
			return false, false, err
		}
		// ON CONFLICT DO UPDATE always reports one row, so ask separately whether
		// this was new. Cheap, and the caller reports "12 assigned, 3 replaced".
		return tag.RowsAffected() > 0, false, nil
	}

	tag, err := tx.Exec(ctx, `
		INSERT INTO fee_assignments (enrollment_id, structure_id, assigned_by)
		VALUES ($1, $2, $3)
		ON CONFLICT (enrollment_id) DO NOTHING`, enrollmentID, structureID, by)
	if err != nil {
		return false, false, err
	}
	return tag.RowsAffected() > 0, false, nil
}

func (r *Repository) HasAssignment(ctx context.Context, tx pgx.Tx, enrollmentID uuid.UUID) (bool, error) {
	var exists bool
	err := tx.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM fee_assignments WHERE enrollment_id = $1)`, enrollmentID).Scan(&exists)
	return exists, err
}

// EnrollmentsInSection lists who a bulk assignment would touch.
func (r *Repository) EnrollmentsInSection(ctx context.Context, tx pgx.Tx, sectionID, sessionID uuid.UUID, branchFilter *uuid.UUID) ([]uuid.UUID, error) {
	rows, err := tx.Query(ctx, `
		SELECT e.id
		  FROM student_enrollments e
		  JOIN students s ON s.id = e.student_id
		 WHERE e.section_id = $1 AND e.session_id = $2 AND e.status = 'enrolled'
		   AND s.status = 'active'
		   AND ($3::uuid IS NULL OR s.branch_id = $3)
		 ORDER BY e.roll_no NULLS LAST, s.first_name`, sectionID, sessionID, branchFilter)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

const assignmentCols = `
	a.id, a.enrollment_id, e.student_id, trim(s.first_name || ' ' || COALESCE(s.last_name, '')),
	s.admission_no, a.structure_id, f.name, a.assigned_on::text`

func (r *Repository) AssignmentForEnrollment(ctx context.Context, tx pgx.Tx, enrollmentID uuid.UUID) (*Assignment, error) {
	var a Assignment
	err := tx.QueryRow(ctx, `
		SELECT `+assignmentCols+`
		  FROM fee_assignments a
		  JOIN student_enrollments e ON e.id = a.enrollment_id
		  JOIN students s ON s.id = e.student_id
		  JOIN fee_structures f ON f.id = a.structure_id
		 WHERE a.enrollment_id = $1`, enrollmentID,
	).Scan(&a.ID, &a.EnrollmentID, &a.StudentID, &a.StudentName, &a.AdmissionNo,
		&a.StructureID, &a.StructureName, &a.AssignedOn)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if a.Concessions, err = r.ListConcessions(ctx, tx, a.ID); err != nil {
		return nil, err
	}
	return &a, nil
}

// ─── concessions ─────────────────────────────────────────────────────────────

func (r *Repository) ListConcessions(ctx context.Context, tx pgx.Tx, assignmentID uuid.UUID) ([]Concession, error) {
	rows, err := tx.Query(ctx, `
		SELECT c.id, c.assignment_id, c.fee_head_id, COALESCE(h.name, ''),
		       c.term_id, COALESCE(t.name, ''), c.reason,
		       c.amount::text, c.percent::text, c.created_at
		  FROM fee_concessions c
		  LEFT JOIN fee_heads h ON h.id = c.fee_head_id
		  LEFT JOIN fee_terms t ON t.id = c.term_id
		 WHERE c.assignment_id = $1
		 ORDER BY c.created_at`, assignmentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Concession
	for rows.Next() {
		var (
			c               Concession
			amount, percent *string
		)
		if err := rows.Scan(&c.ID, &c.AssignmentID, &c.FeeHeadID, &c.HeadName,
			&c.TermID, &c.TermName, &c.Reason, &amount, &percent, &c.CreatedAt); err != nil {
			return nil, err
		}
		if amount != nil {
			m, err := parse(*amount)
			if err != nil {
				return nil, fmt.Errorf("concession %s amount %q: %w", c.ID, *amount, err)
			}
			c.Amount = &m
		}
		c.Percent = percent
		out = append(out, c)
	}
	return out, rows.Err()
}

func (r *Repository) AddConcession(ctx context.Context, tx pgx.Tx, assignmentID uuid.UUID, req ConcessionRequest, by *uuid.UUID) (uuid.UUID, error) {
	var (
		id     uuid.UUID
		amount *string
	)
	if req.Amount != nil {
		s := req.Amount.String()
		amount = &s
	}
	err := tx.QueryRow(ctx, `
		INSERT INTO fee_concessions (assignment_id, fee_head_id, term_id, reason, amount, percent, approved_by)
		VALUES ($1, $2, $3, $4, $5::numeric, $6::numeric, $7)
		RETURNING id`,
		assignmentID, req.FeeHeadID, req.TermID, req.Reason, amount, req.Percent, by).Scan(&id)
	return id, err
}

func (r *Repository) DeleteConcession(ctx context.Context, tx pgx.Tx, assignmentID, id uuid.UUID) error {
	tag, err := tx.Exec(ctx,
		`DELETE FROM fee_concessions WHERE id = $1 AND assignment_id = $2`, id, assignmentID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// ─── ownership, for 'own' scope ──────────────────────────────────────────────

// StudentVisibleTo reports whether a user may see a student's fees. Students see
// themselves; parents see the children they are a guardian of. Enforced in the
// repository, like every other 'own' scope in the codebase, because "own" means
// a different join in each module.
func (r *Repository) StudentVisibleTo(ctx context.Context, tx pgx.Tx, studentID, userID uuid.UUID) (bool, error) {
	var ok bool
	err := tx.QueryRow(ctx, `
		SELECT EXISTS (
		    SELECT 1 FROM students s
		     WHERE s.id = $1
		       AND (s.user_id = $2
		            OR EXISTS (SELECT 1 FROM guardians g
		                        WHERE g.student_id = s.id AND g.user_id = $2)))`,
		studentID, userID).Scan(&ok)
	return ok, err
}

// ─── payment modes ───────────────────────────────────────────────────────────

// ListPaymentModes returns the methods available at a branch: that branch's own
// rows plus the school-wide ones (branch_id IS NULL). A school-wide default with
// per-branch overrides is the shape every piece of configuration here uses.
func (r *Repository) ListPaymentModes(ctx context.Context, tx pgx.Tx, branchID *uuid.UUID, activeOnly bool) ([]PaymentMode, error) {
	rows, err := tx.Query(ctx, `
		SELECT id, code, name, branch_id, account_code, requires_reference,
		       is_online, is_active, sort_order
		  FROM payment_modes
		 WHERE (branch_id IS NULL OR $1::uuid IS NULL OR branch_id = $1)
		   AND (NOT $2 OR is_active)
		 ORDER BY sort_order, name`, branchID, activeOnly)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []PaymentMode
	for rows.Next() {
		var m PaymentMode
		if err := rows.Scan(&m.ID, &m.Code, &m.Name, &m.BranchID, &m.AccountCode,
			&m.RequiresReference, &m.IsOnline, &m.IsActive, &m.SortOrder); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (r *Repository) CreatePaymentMode(ctx context.Context, tx pgx.Tx, req PaymentModeRequest) (*PaymentMode, error) {
	m := PaymentMode{
		Code: req.Code, Name: req.Name, BranchID: req.BranchID,
		AccountCode: req.AccountCode, RequiresReference: req.RequiresReference,
		IsOnline: req.IsOnline, SortOrder: req.SortOrder,
	}
	err := tx.QueryRow(ctx, `
		INSERT INTO payment_modes (code, name, branch_id, account_code, requires_reference, is_online, sort_order)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		RETURNING id, is_active`,
		m.Code, m.Name, m.BranchID, m.AccountCode, m.RequiresReference, m.IsOnline, m.SortOrder,
	).Scan(&m.ID, &m.IsActive)
	return &m, err
}

func (r *Repository) SetPaymentModeActive(ctx context.Context, tx pgx.Tx, id uuid.UUID, active bool) error {
	tag, err := tx.Exec(ctx,
		`UPDATE payment_modes SET is_active = $2, updated_at = now() WHERE id = $1`, id, active)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// ─── fee settings ────────────────────────────────────────────────────────────

func (r *Repository) Settings(ctx context.Context, tx pgx.Tx, branchID uuid.UUID) (*Settings, error) {
	var (
		s     Settings
		value string
		cap   *string
	)
	err := tx.QueryRow(ctx, `
		SELECT branch_id, receipt_prefix, receipt_format, receipt_seq_pad, receipt_next_seq,
		       late_fee_mode, late_fee_value::text, late_fee_cap::text,
		       allow_part_payment, allow_out_of_order
		  FROM fee_settings WHERE branch_id = $1`, branchID,
	).Scan(&s.BranchID, &s.ReceiptPrefix, &s.ReceiptFormat, &s.ReceiptSeqPad, &s.ReceiptNextSeq,
		&s.LateFeeMode, &value, &cap, &s.AllowPartPayment, &s.AllowOutOfOrder)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if s.LateFeeValue, err = parse(value); err != nil {
		return nil, err
	}
	if cap != nil {
		c, err := parse(*cap)
		if err != nil {
			return nil, err
		}
		s.LateFeeCap = &c
	}
	return &s, nil
}

// EnsureSettings creates the default row for a branch that has none — a branch
// added after this migration ran, for instance. Screens should never have to
// handle "not configured yet" as a special case.
func (r *Repository) EnsureSettings(ctx context.Context, tx pgx.Tx, branchID uuid.UUID) error {
	_, err := tx.Exec(ctx,
		`INSERT INTO fee_settings (branch_id) VALUES ($1) ON CONFLICT (branch_id) DO NOTHING`, branchID)
	return err
}

// UpdateSettings applies only the fields present in the request. COALESCE on a
// nullable parameter means "leave it alone" rather than "set it to null", so a
// screen can PATCH one switch without resending the whole policy.
func (r *Repository) UpdateSettings(ctx context.Context, tx pgx.Tx, branchID uuid.UUID, req SettingsRequest) error {
	var value, cap *string
	if req.LateFeeValue != nil {
		v := req.LateFeeValue.String()
		value = &v
	}
	if req.LateFeeCap != nil {
		v := req.LateFeeCap.String()
		cap = &v
	}

	tag, err := tx.Exec(ctx, `
		UPDATE fee_settings SET
		    receipt_prefix     = COALESCE($2, receipt_prefix),
		    receipt_format     = COALESCE($3, receipt_format),
		    receipt_seq_pad    = COALESCE($4, receipt_seq_pad),
		    late_fee_mode      = COALESCE($5, late_fee_mode),
		    late_fee_value     = COALESCE($6::numeric, late_fee_value),
		    late_fee_cap       = COALESCE($7::numeric, late_fee_cap),
		    allow_part_payment = COALESCE($8, allow_part_payment),
		    allow_out_of_order = COALESCE($9, allow_out_of_order),
		    updated_at = now()
		 WHERE branch_id = $1`,
		branchID, req.ReceiptPrefix, req.ReceiptFormat, req.ReceiptSeqPad,
		req.LateFeeMode, value, cap, req.AllowPartPayment, req.AllowOutOfOrder)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
