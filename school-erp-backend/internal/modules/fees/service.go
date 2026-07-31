package fees

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/school-erp/backend/internal/httpx"
	"github.com/school-erp/backend/internal/modules/ledger"
)

type Service struct {
	repo *Repository
	// Set by WithLedger. Stage 3's fee-plan endpoints move no money and need no
	// ledger; everything in collect_service.go refuses to run without one.
	ledger *ledger.Service
}

func NewService(r *Repository) *Service { return &Service{repo: r} }

// parseDate reads an optional YYYY-MM-DD from a request. An empty or malformed
// value means "today", which the caller expresses by leaving the posting's zero
// Date in place.
func parseDate(s string) (time.Time, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, errors.New("no date given")
	}
	return time.Parse("2006-01-02", s)
}

var errNoSession = httpx.NewError(http.StatusConflict, "no_active_session",
	"No academic session is active. Create one before setting up fees.")

func activeSession(ctx context.Context, tx pgx.Tx) (uuid.UUID, error) {
	var id uuid.UUID
	err := tx.QueryRow(ctx, `SELECT id FROM academic_sessions WHERE is_active`).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, errNoSession
	}
	return id, err
}

func sessionOr(ctx context.Context, tx pgx.Tx, given *uuid.UUID) (uuid.UUID, error) {
	if given != nil {
		return *given, nil
	}
	return activeSession(ctx, tx)
}

// ─── heads and terms ─────────────────────────────────────────────────────────

func (s *Service) ListHeads(ctx context.Context, tx pgx.Tx, activeOnly bool) ([]Head, error) {
	return s.repo.ListHeads(ctx, tx, activeOnly)
}

func (s *Service) CreateHead(ctx context.Context, tx pgx.Tx, req HeadRequest) (*Head, error) {
	req.Code = strings.ToUpper(strings.TrimSpace(req.Code))
	if req.IncomeAccountCode == "" {
		req.IncomeAccountCode = ledger.AccFeeIncome
	}
	// A refundable head is money held, not earned. Forcing the account here means
	// a school cannot accidentally book caution deposits as income by picking the
	// wrong dropdown.
	if req.IsRefundable != nil && *req.IsRefundable {
		req.IncomeAccountCode = ledger.AccSecurityDeposit
	}

	h, err := s.repo.CreateHead(ctx, tx, req)
	if err != nil {
		if strings.Contains(err.Error(), "duplicate key") {
			return nil, httpx.NewError(http.StatusConflict, "code_taken",
				"A fee head with this code already exists")
		}
		return nil, err
	}
	return h, nil
}

func (s *Service) ListTerms(ctx context.Context, tx pgx.Tx, sessionID *uuid.UUID) ([]Term, error) {
	sid, err := sessionOr(ctx, tx, sessionID)
	if err != nil {
		return nil, err
	}
	return s.repo.ListTerms(ctx, tx, sid)
}

func (s *Service) CreateTerm(ctx context.Context, tx pgx.Tx, req TermRequest) (*Term, error) {
	sid, err := sessionOr(ctx, tx, req.SessionID)
	if err != nil {
		return nil, err
	}
	t, err := s.repo.CreateTerm(ctx, tx, sid, req)
	if err != nil {
		switch {
		case strings.Contains(err.Error(), "fee_terms_seq_uniq"):
			return nil, httpx.NewError(http.StatusConflict, "sequence_taken",
				"Another term already has this sequence number")
		case strings.Contains(err.Error(), "fee_terms_name_uniq"):
			return nil, httpx.NewError(http.StatusConflict, "name_taken",
				"A term with this name already exists in this session")
		case strings.Contains(err.Error(), "fee_terms_grace_after_due"):
			return nil, httpx.Invalid("The grace date cannot be before the due date",
				map[string]string{"grace_until": "before_due_date"})
		case strings.Contains(err.Error(), "invalid input syntax for type date"):
			return nil, httpx.Invalid("Dates must be YYYY-MM-DD", nil)
		}
		return nil, err
	}
	return t, nil
}

// ─── structures ──────────────────────────────────────────────────────────────

func (s *Service) ListStructures(ctx context.Context, tx pgx.Tx, actor *httpx.Actor,
	sessionID, classID *uuid.UUID) ([]Structure, error) {

	sid, err := sessionOr(ctx, tx, sessionID)
	if err != nil {
		return nil, err
	}
	return s.repo.ListStructures(ctx, tx, sid, httpx.BranchFilter(actor, "fee.read"), classID)
}

func (s *Service) GetStructure(ctx context.Context, tx pgx.Tx, actor *httpx.Actor, id uuid.UUID) (*Structure, error) {
	out, err := s.repo.GetStructure(ctx, tx, id, httpx.BranchFilter(actor, "fee.read"))
	if errors.Is(err, ErrNotFound) {
		return nil, httpx.ErrNotFound
	}
	return out, err
}

func (s *Service) CreateStructure(ctx context.Context, tx pgx.Tx, actor *httpx.Actor, req StructureRequest) (*Structure, error) {
	branchID, err := httpx.ResolveWriteBranch(ctx, tx, actor, req.BranchID, "fee.manage")
	if err != nil {
		return nil, err
	}
	sid, err := sessionOr(ctx, tx, req.SessionID)
	if err != nil {
		return nil, err
	}
	if err := validateItems(req.Items); err != nil {
		return nil, err
	}

	id, err := s.repo.CreateStructure(ctx, tx, branchID, sid, req)
	if err != nil {
		if strings.Contains(err.Error(), "duplicate key") {
			return nil, httpx.NewError(http.StatusConflict, "name_taken",
				"A fee structure with this name already exists for this session")
		}
		return nil, err
	}
	if err := s.repo.ReplaceItems(ctx, tx, id, req.Items); err != nil {
		return nil, itemWriteError(err)
	}
	return s.repo.GetStructure(ctx, tx, id, nil)
}

// UpdateItems replaces a structure's lines. Refused once published: amounts a
// school has already billed against must not change underneath the invoices.
func (s *Service) UpdateItems(ctx context.Context, tx pgx.Tx, actor *httpx.Actor, id uuid.UUID, items []ItemRequest) (*Structure, error) {
	if _, err := s.GetStructure(ctx, tx, actor, id); err != nil {
		return nil, err
	}
	published, err := s.repo.IsPublished(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	if published {
		return nil, httpx.NewError(http.StatusConflict, "structure_published",
			"This structure has been published and cannot be edited. Create a new one instead.")
	}
	if err := validateItems(items); err != nil {
		return nil, err
	}
	if err := s.repo.ReplaceItems(ctx, tx, id, items); err != nil {
		return nil, itemWriteError(err)
	}
	return s.repo.GetStructure(ctx, tx, id, nil)
}

func (s *Service) PublishStructure(ctx context.Context, tx pgx.Tx, actor *httpx.Actor, id uuid.UUID) (*Structure, error) {
	st, err := s.GetStructure(ctx, tx, actor, id)
	if err != nil {
		return nil, err
	}
	if len(st.Items) == 0 {
		return nil, httpx.Invalid("This structure has no fee lines to publish", nil)
	}
	if err := s.repo.PublishStructure(ctx, tx, id); err != nil {
		if errors.Is(err, ErrNotFound) {
			return nil, httpx.NewError(http.StatusConflict, "already_published",
				"This structure is already published")
		}
		return nil, err
	}
	return s.repo.GetStructure(ctx, tx, id, nil)
}

// CopyStructure clones a structure into another branch, another session, or both.
//
// This is how a chain actually works: one campus designs the fee plan and the
// others start from it. It is also the April rollover — copy last year's
// structure into the new session with a percentage bump.
//
// Cross-school copying needs no check. The source is read through the request's
// tenant transaction, which is pinned to one school's schema, so a structure
// belonging to another school is not visible to the SELECT at all. The branch
// named in the request is resolved against `branches` in that same schema.
func (s *Service) CopyStructure(ctx context.Context, tx pgx.Tx, actor *httpx.Actor,
	sourceID uuid.UUID, req CopyStructureRequest) (*Structure, error) {

	source, err := s.GetStructure(ctx, tx, actor, sourceID)
	if err != nil {
		return nil, err
	}

	// The target branch goes through the same resolver as any other write, so a
	// branch-scoped user can only copy *into* their own branch however they fill
	// in the body.
	targetBranch, err := httpx.ResolveWriteBranch(ctx, tx, actor, req.BranchID, "fee.manage")
	if err != nil {
		return nil, err
	}

	targetSession := source.SessionID
	if req.SessionID != nil {
		targetSession = *req.SessionID
	}

	items, err := s.remapItems(ctx, tx, source, targetSession, req.AdjustPercent)
	if err != nil {
		return nil, err
	}

	id, err := s.repo.CreateStructure(ctx, tx, targetBranch, targetSession, StructureRequest{
		ClassID: req.ClassID,
		Name:    req.Name,
	})
	if err != nil {
		if strings.Contains(err.Error(), "duplicate key") {
			return nil, httpx.NewError(http.StatusConflict, "name_taken",
				"A fee structure with this name already exists for that session and branch")
		}
		return nil, err
	}
	if err := s.repo.ReplaceItems(ctx, tx, id, items); err != nil {
		return nil, itemWriteError(err)
	}
	// The copy is deliberately unpublished: it exists to be adjusted before it is
	// billed against.
	return s.repo.GetStructure(ctx, tx, id, nil)
}

// remapItems rewrites a structure's lines for the target session, applying an
// optional percentage adjustment.
func (s *Service) remapItems(ctx context.Context, tx pgx.Tx, source *Structure,
	targetSession uuid.UUID, adjust *string) ([]ItemRequest, error) {

	factor := int64(10000) // 100.00%, in hundredths of a percent
	if adjust != nil && strings.TrimSpace(*adjust) != "" {
		pct, err := ledger.ParseMoney(*adjust)
		if err != nil || !pct.IsPositive() {
			return nil, httpx.Invalid("adjust_percent must be a positive number, e.g. 110 for a 10% increase",
				map[string]string{"adjust_percent": "invalid"})
		}
		factor = int64(pct)
	}

	// Same session: term ids carry over unchanged.
	termFor := func(it Item) (uuid.UUID, error) { return it.TermID, nil }

	if targetSession != source.SessionID {
		target, err := s.repo.ListTerms(ctx, tx, targetSession)
		if err != nil {
			return nil, err
		}
		bySeq := make(map[int]uuid.UUID, len(target))
		for _, t := range target {
			bySeq[t.Sequence] = t.ID
		}
		termFor = func(it Item) (uuid.UUID, error) {
			id, ok := bySeq[it.Sequence]
			if !ok {
				// Better to refuse than to silently drop an instalment: a
				// structure missing Term 3 would under-bill every student on it.
				return uuid.Nil, httpx.Invalid(
					"The target session has no term with sequence "+strconv.Itoa(it.Sequence)+
						". Create its terms before copying.",
					map[string]string{"session_id": "missing_term"})
			}
			return id, nil
		}
	}

	out := make([]ItemRequest, 0, len(source.Items))
	for _, it := range source.Items {
		termID, err := termFor(it)
		if err != nil {
			return nil, err
		}
		out = append(out, ItemRequest{
			FeeHeadID: it.FeeHeadID,
			TermID:    termID,
			Amount:    percentOf(it.Amount, factor),
		})
	}
	return out, nil
}

func validateItems(items []ItemRequest) error {
	seen := make(map[string]struct{}, len(items))
	for i, it := range items {
		if it.Amount.IsNegative() {
			return httpx.Invalid("A fee line cannot be negative — record a concession instead",
				map[string]string{"items": "negative_amount"})
		}
		// Two lines for the same head in the same term would silently double the
		// charge, and the unique index would only catch it on the second write.
		key := it.FeeHeadID.String() + "|" + it.TermID.String()
		if _, dup := seen[key]; dup {
			return httpx.Invalid("The same fee head appears twice in one term",
				map[string]string{"items": "duplicate_head_term"})
		}
		seen[key] = struct{}{}
		_ = i
	}
	return nil
}

func itemWriteError(err error) error {
	if strings.Contains(err.Error(), "foreign key") {
		return httpx.Invalid("Unknown fee head or term", nil)
	}
	return err
}

// ─── assignment ──────────────────────────────────────────────────────────────

func (s *Service) Assign(ctx context.Context, tx pgx.Tx, actor *httpx.Actor, req AssignRequest) (*Assignment, error) {
	sid, err := activeSession(ctx, tx)
	if err != nil {
		return nil, err
	}

	// The structure must be in scope before anything is written, or a branch user
	// could put their student on another campus's plan by guessing an id.
	if _, err := s.GetStructure(ctx, tx, actor, req.StructureID); err != nil {
		return nil, err
	}

	enrollmentID, err := s.resolveEnrollment(ctx, tx, req, sid)
	if err != nil {
		return nil, err
	}

	// Replacing is explicit at this endpoint: a single assignment is a deliberate
	// act, so overwriting a plan somebody chose on purpose is what the caller
	// means when they call it again.
	if _, _, err := s.repo.Assign(ctx, tx, enrollmentID, req.StructureID, &actor.UserID, true); err != nil {
		return nil, err
	}
	return s.repo.AssignmentForEnrollment(ctx, tx, enrollmentID)
}

func (s *Service) resolveEnrollment(ctx context.Context, tx pgx.Tx, req AssignRequest, sessionID uuid.UUID) (uuid.UUID, error) {
	switch {
	case req.EnrollmentID != nil:
		return *req.EnrollmentID, nil
	case req.StudentID != nil:
		id, err := s.repo.EnrollmentForStudent(ctx, tx, *req.StudentID, sessionID)
		if errors.Is(err, ErrNotFound) {
			return uuid.Nil, httpx.Invalid("That student is not enrolled in the current session",
				map[string]string{"student_id": "not_enrolled"})
		}
		return id, err
	default:
		return uuid.Nil, httpx.Invalid("Provide either enrollment_id or student_id",
			map[string]string{"student_id": "required"})
	}
}

// BulkAssign puts a whole section on one structure, which is how a school
// actually does this: forty students in March, not one at a time.
func (s *Service) BulkAssign(ctx context.Context, tx pgx.Tx, actor *httpx.Actor, req BulkAssignRequest) (*BulkAssignResult, error) {
	sid, err := activeSession(ctx, tx)
	if err != nil {
		return nil, err
	}
	if _, err := s.GetStructure(ctx, tx, actor, req.StructureID); err != nil {
		return nil, err
	}

	enrollments, err := s.repo.EnrollmentsInSection(ctx, tx, req.SectionID, sid,
		httpx.BranchFilter(actor, "fee.manage"))
	if err != nil {
		return nil, err
	}

	out := &BulkAssignResult{}
	for _, e := range enrollments {
		existing, err := s.repo.HasAssignment(ctx, tx, e)
		if err != nil {
			return nil, err
		}
		// Without Replace, a student already on a plan is left alone. Re-running a
		// bulk assign must not move a child who was deliberately put on a
		// different structure — the sibling discount case, every year.
		if existing && !req.Replace {
			out.Skipped++
			continue
		}
		if _, _, err := s.repo.Assign(ctx, tx, e, req.StructureID, &actor.UserID, true); err != nil {
			return nil, err
		}
		if existing {
			out.Replaced++
		} else {
			out.Assigned++
		}
	}
	return out, nil
}

// ─── the demand ──────────────────────────────────────────────────────────────

// Demand is what a student owes for the session, after concessions.
func (s *Service) Demand(ctx context.Context, tx pgx.Tx, actor *httpx.Actor, studentID uuid.UUID) (*Demand, error) {
	if err := s.assertVisible(ctx, tx, actor, studentID); err != nil {
		return nil, err
	}

	sid, err := activeSession(ctx, tx)
	if err != nil {
		return nil, err
	}
	enrollmentID, err := s.repo.EnrollmentForStudent(ctx, tx, studentID, sid)
	if errors.Is(err, ErrNotFound) {
		return nil, httpx.ErrNotFound
	}
	if err != nil {
		return nil, err
	}

	assignment, err := s.repo.AssignmentForEnrollment(ctx, tx, enrollmentID)
	if errors.Is(err, ErrNotFound) {
		// Enrolled but not yet on a fee plan. An empty demand rather than a 404:
		// the student exists and owes nothing yet, and the parent app should say
		// so rather than show an error.
		return &Demand{EnrollmentID: enrollmentID, StudentID: studentID}, nil
	}
	if err != nil {
		return nil, err
	}

	items, err := s.repo.StructureItems(ctx, tx, assignment.StructureID)
	if err != nil {
		return nil, err
	}
	terms, err := s.repo.TermsByID(ctx, tx, sid)
	if err != nil {
		return nil, err
	}

	d := ComputeDemand(items, assignment.Concessions, terms)
	d.EnrollmentID = enrollmentID
	d.StudentID = studentID
	d.StudentName = assignment.StudentName
	d.StructureID = assignment.StructureID
	return &d, nil
}

// assertVisible applies 'own' scope. A 404 rather than a 403: confirming the
// student exists would leak the roll to a parent probing ids.
func (s *Service) assertVisible(ctx context.Context, tx pgx.Tx, actor *httpx.Actor, studentID uuid.UUID) error {
	if !httpx.IsOwnScope(actor, "fee.read") {
		return nil
	}
	ok, err := s.repo.StudentVisibleTo(ctx, tx, studentID, actor.UserID)
	if err != nil {
		return err
	}
	if !ok {
		return httpx.ErrNotFound
	}
	return nil
}

// ─── concessions ─────────────────────────────────────────────────────────────

func (s *Service) AddConcession(ctx context.Context, tx pgx.Tx, actor *httpx.Actor,
	studentID uuid.UUID, req ConcessionRequest) (*Assignment, error) {

	if (req.Amount == nil) == (req.Percent == nil) {
		return nil, httpx.Invalid("Give either an amount or a percentage, not both",
			map[string]string{"amount": "exactly_one"})
	}
	if req.Amount != nil && !req.Amount.IsPositive() {
		return nil, httpx.Invalid("A concession must be more than zero",
			map[string]string{"amount": "must_be_positive"})
	}
	if req.Percent != nil {
		pct, err := ledger.ParseMoney(*req.Percent)
		if err != nil || !pct.IsPositive() || pct > 10000 {
			return nil, httpx.Invalid("A percentage must be between 0 and 100",
				map[string]string{"percent": "out_of_range"})
		}
	}

	sid, err := activeSession(ctx, tx)
	if err != nil {
		return nil, err
	}
	enrollmentID, err := s.repo.EnrollmentForStudent(ctx, tx, studentID, sid)
	if errors.Is(err, ErrNotFound) {
		return nil, httpx.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	assignment, err := s.repo.AssignmentForEnrollment(ctx, tx, enrollmentID)
	if errors.Is(err, ErrNotFound) {
		return nil, httpx.NewError(http.StatusConflict, "no_fee_structure",
			"Assign a fee structure before granting a concession")
	}
	if err != nil {
		return nil, err
	}

	if _, err := s.repo.AddConcession(ctx, tx, assignment.ID, req, &actor.UserID); err != nil {
		if strings.Contains(err.Error(), "fee_concessions_one_kind") {
			return nil, httpx.Invalid("A concession must be a positive amount or a percentage up to 100", nil)
		}
		if strings.Contains(err.Error(), "foreign key") {
			return nil, httpx.Invalid("Unknown fee head or term", nil)
		}
		return nil, err
	}
	return s.repo.AssignmentForEnrollment(ctx, tx, enrollmentID)
}

func (s *Service) RemoveConcession(ctx context.Context, tx pgx.Tx, actor *httpx.Actor,
	studentID, concessionID uuid.UUID) error {

	sid, err := activeSession(ctx, tx)
	if err != nil {
		return err
	}
	enrollmentID, err := s.repo.EnrollmentForStudent(ctx, tx, studentID, sid)
	if errors.Is(err, ErrNotFound) {
		return httpx.ErrNotFound
	}
	if err != nil {
		return err
	}
	assignment, err := s.repo.AssignmentForEnrollment(ctx, tx, enrollmentID)
	if err != nil {
		return httpx.ErrNotFound
	}
	// Scoped to this assignment, so a concession id from another student cannot
	// be deleted by guessing.
	if err := s.repo.DeleteConcession(ctx, tx, assignment.ID, concessionID); err != nil {
		if errors.Is(err, ErrNotFound) {
			return httpx.ErrNotFound
		}
		return err
	}
	return nil
}

func (s *Service) Assignment(ctx context.Context, tx pgx.Tx, actor *httpx.Actor, studentID uuid.UUID) (*Assignment, error) {
	if err := s.assertVisible(ctx, tx, actor, studentID); err != nil {
		return nil, err
	}
	sid, err := activeSession(ctx, tx)
	if err != nil {
		return nil, err
	}
	enrollmentID, err := s.repo.EnrollmentForStudent(ctx, tx, studentID, sid)
	if errors.Is(err, ErrNotFound) {
		return nil, httpx.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	out, err := s.repo.AssignmentForEnrollment(ctx, tx, enrollmentID)
	if errors.Is(err, ErrNotFound) {
		return nil, httpx.ErrNotFound
	}
	return out, err
}

// ─── configuration a school edits for itself ─────────────────────────────────

// PaymentModes lists the methods available at a branch. The collection screen
// renders whatever comes back rather than a list baked into the UI, so a school
// adding "Paytm QR" sees it appear without a deploy.
func (s *Service) PaymentModes(ctx context.Context, tx pgx.Tx, actor *httpx.Actor, includeInactive bool) ([]PaymentMode, error) {
	return s.repo.ListPaymentModes(ctx, tx, httpx.BranchFilter(actor, "fee.read"), !includeInactive)
}

func (s *Service) CreatePaymentMode(ctx context.Context, tx pgx.Tx, actor *httpx.Actor, req PaymentModeRequest) (*PaymentMode, error) {
	req.Code = strings.ToUpper(strings.TrimSpace(req.Code))
	if req.AccountCode == "" {
		// Cash lands in cash; everything else defaults to the bank. A school with
		// a separate account per campus overrides this per mode.
		req.AccountCode = ledger.AccBank
		if req.Code == "CASH" {
			req.AccountCode = ledger.AccCash
		}
	}
	// A branch-scoped user can only add a mode for their own branch.
	if scoped := httpx.BranchFilter(actor, "fee.manage"); scoped != nil {
		req.BranchID = scoped
	}

	m, err := s.repo.CreatePaymentMode(ctx, tx, req)
	if err != nil {
		if strings.Contains(err.Error(), "duplicate key") {
			return nil, httpx.NewError(http.StatusConflict, "code_taken",
				"A payment mode with this code already exists here")
		}
		return nil, err
	}
	return m, nil
}

func (s *Service) SetPaymentModeActive(ctx context.Context, tx pgx.Tx, id uuid.UUID, active bool) error {
	if err := s.repo.SetPaymentModeActive(ctx, tx, id, active); err != nil {
		if errors.Is(err, ErrNotFound) {
			return httpx.ErrNotFound
		}
		return err
	}
	return nil
}

// Settings returns one branch's fee policy, creating the default row if the
// branch predates the settings table. No screen should have to render a
// "not configured" state for something that has a sensible default.
func (s *Service) Settings(ctx context.Context, tx pgx.Tx, actor *httpx.Actor, branchID *uuid.UUID) (*Settings, error) {
	id, err := httpx.ResolveWriteBranch(ctx, tx, actor, branchID, "fee.read")
	if err != nil {
		return nil, err
	}
	if err := s.repo.EnsureSettings(ctx, tx, id); err != nil {
		return nil, err
	}
	return s.repo.Settings(ctx, tx, id)
}

func (s *Service) UpdateSettings(ctx context.Context, tx pgx.Tx, actor *httpx.Actor, req SettingsRequest) (*Settings, error) {
	id, err := httpx.ResolveWriteBranch(ctx, tx, actor, req.BranchID, "fee.manage")
	if err != nil {
		return nil, err
	}
	if req.LateFeeMode != nil {
		switch *req.LateFeeMode {
		case "none", "flat", "per_day", "percent":
		default:
			return nil, httpx.Invalid("late_fee_mode must be none, flat, per_day or percent",
				map[string]string{"late_fee_mode": "invalid"})
		}
	}
	if req.ReceiptFormat != nil && !strings.Contains(*req.ReceiptFormat, "{SEQ}") {
		// Without the sequence token every receipt would carry the same number,
		// which is worse than an ugly format.
		return nil, httpx.Invalid("The receipt format must contain {SEQ}",
			map[string]string{"receipt_format": "missing_seq"})
	}

	if err := s.repo.EnsureSettings(ctx, tx, id); err != nil {
		return nil, err
	}
	if err := s.repo.UpdateSettings(ctx, tx, id, req); err != nil {
		if errors.Is(err, ErrNotFound) {
			return nil, httpx.ErrNotFound
		}
		return nil, err
	}
	return s.repo.Settings(ctx, tx, id)
}
