package student

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/school-erp/backend/internal/httpx"
)

// LoginQueue records that a person should be given a login. It is an interface
// so this package does not depend on the identity module, and because the queue
// is the only part of provisioning that can happen in this transaction — the
// login itself lives in another database. See tenant/000009.
type LoginQueue interface {
	Enqueue(ctx context.Context, tx pgx.Tx, subjectType string, subjectID, branchID uuid.UUID) error
	// ProvisionLogins asks the worker to drain the queue now. Called after the
	// request commits, so a parent gets their login in seconds rather than
	// waiting for the ten-minute tick.
	ProvisionLogins(ctx context.Context, tenantID uuid.UUID) error
}

type Service struct {
	repo   *Repository
	logins LoginQueue
}

func NewService(r *Repository, q LoginQueue) *Service {
	return &Service{repo: r, logins: q}
}

// AfterWrite is called once the request transaction has committed. Enqueue
// failures are deliberately not returned: the queue rows are already durable,
// and the identity tick picks them up regardless. Failing the admission because
// a Redis hiccup delayed a welcome SMS would be the wrong trade.
func (s *Service) AfterWrite(ctx context.Context, actor *httpx.Actor) {
	if s.logins == nil || actor.TenantID == nil {
		return
	}
	_ = s.logins.ProvisionLogins(ctx, *actor.TenantID)
}

var errNoSession = httpx.NewError(http.StatusConflict, "no_active_session",
	"No academic session is active. Create one before admitting students.")

func activeSession(ctx context.Context, tx pgx.Tx) (uuid.UUID, error) {
	var id uuid.UUID
	err := tx.QueryRow(ctx, `SELECT id FROM academic_sessions WHERE is_active`).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, errNoSession
	}
	return id, err
}

// owner returns the user id to restrict results by, for roles granted 'own'
// scope. Students see themselves; parents see the children they are a guardian
// of. Everyone else gets nil and is limited only by branch.
func owner(actor *httpx.Actor) *uuid.UUID {
	if httpx.IsOwnScope(actor, "student.read") {
		return &actor.UserID
	}
	return nil
}

func (s *Service) List(ctx context.Context, tx pgx.Tx, actor *httpx.Actor, q ListQuery) ([]Student, int64, error) {
	if q.Page < 1 {
		q.Page = 1
	}
	if q.PerPage < 1 || q.PerPage > 200 {
		q.PerPage = 25
	}

	sessionID := uuid.Nil
	if q.SessionID != nil {
		sessionID = *q.SessionID
	} else {
		var err error
		if sessionID, err = activeSession(ctx, tx); err != nil {
			return nil, 0, err
		}
	}

	return s.repo.List(ctx, tx, sessionID,
		httpx.BranchFilter(actor, "student.read"), owner(actor), q)
}

func (s *Service) Get(ctx context.Context, tx pgx.Tx, actor *httpx.Actor, id uuid.UUID) (*Student, error) {
	sessionID, err := activeSession(ctx, tx)
	if err != nil {
		return nil, err
	}

	st, err := s.repo.Get(ctx, tx, sessionID, id)
	if errors.Is(err, ErrNotFound) {
		return nil, httpx.ErrNotFound
	}
	if err != nil {
		return nil, err
	}

	// 404 rather than 403 for out-of-scope records: a 403 confirms the student
	// exists, which is itself information about another branch or family.
	if scoped := httpx.BranchFilter(actor, "student.read"); scoped != nil && *scoped != st.BranchID {
		return nil, httpx.ErrNotFound
	}
	if o := owner(actor); o != nil && !belongsTo(st, *o) {
		return nil, httpx.ErrNotFound
	}
	return st, nil
}

func belongsTo(st *Student, userID uuid.UUID) bool {
	if st.UserID != nil && *st.UserID == userID {
		return true
	}
	for _, g := range st.Guardians {
		if g.UserID != nil && *g.UserID == userID {
			return true
		}
	}
	return false
}

// Admit creates the student, their enrolment and their guardians in one
// transaction. The request middleware owns that transaction, so a failure at any
// step rolls back all three — there is no halfway state where a child exists but
// has no class or no contactable adult.
func (s *Service) Admit(ctx context.Context, tx pgx.Tx, actor *httpx.Actor, req AdmitRequest) (*Student, error) {
	// The branch comes from the class, not from the request body. class_id is
	// already required and a class belongs to exactly one branch, so asking for
	// branch_id as well is redundant and only creates a way for the two to
	// disagree.
	classBranch, err := s.repo.ClassBranch(ctx, tx, req.ClassID)
	if errors.Is(err, ErrNotFound) {
		return nil, httpx.Invalid("Unknown class", map[string]string{"class_id": "not_found"})
	}
	if err != nil {
		return nil, err
	}

	branchID := classBranch
	if scoped := httpx.BranchFilter(actor, "student.manage"); scoped != nil && *scoped != classBranch {
		// A branch-scoped user naming a class in another campus.
		return nil, httpx.Invalid("That class belongs to a different branch",
			map[string]string{"class_id": "wrong_branch"})
	}
	if req.BranchID != nil && *req.BranchID != classBranch {
		return nil, httpx.Invalid("branch_id does not match the branch of the selected class",
			map[string]string{"branch_id": "mismatch"})
	}

	sessionID := uuid.Nil
	if req.SessionID != nil {
		sessionID = *req.SessionID
	} else if sessionID, err = activeSession(ctx, tx); err != nil {
		return nil, err
	}

	ok, err := s.repo.SectionBelongsToClass(ctx, tx, req.ClassID, req.SectionID)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, httpx.Invalid("That section is not part of the selected class",
			map[string]string{"section_id": "wrong_class"})
	}

	admissionNo := strings.TrimSpace(req.AdmissionNo)
	if admissionNo == "" {
		if admissionNo, err = s.repo.NextAdmissionNo(ctx, tx, branchID, "ADM"); err != nil {
			return nil, err
		}
	}

	studentID, err := s.repo.Create(ctx, tx, branchID, admissionNo, req)
	if err != nil {
		switch {
		case strings.Contains(err.Error(), "duplicate key"):
			return nil, httpx.NewError(http.StatusConflict, "admission_no_taken",
				"That admission number is already in use")
		case strings.Contains(err.Error(), "invalid input syntax for type date"):
			return nil, httpx.Invalid("Dates must be YYYY-MM-DD", nil)
		case strings.Contains(err.Error(), "foreign key"):
			return nil, httpx.Invalid("Unknown category or house", nil)
		}
		return nil, err
	}

	if _, err := s.repo.Enroll(ctx, tx, studentID, sessionID, req.ClassID, req.SectionID, req.RollNo); err != nil {
		if strings.Contains(err.Error(), "enrollments_roll_uniq") {
			return nil, httpx.NewError(http.StatusConflict, "roll_no_taken",
				"That roll number is already used in this section")
		}
		return nil, err
	}

	for _, g := range req.Guardians {
		guardian, err := s.repo.AddGuardian(ctx, tx, studentID, g)
		if err != nil {
			return nil, err
		}
		// Only the primary guardian. Provisioning a login for every father,
		// mother and guardian on file triples the account count to serve one
		// family; the second parent is added deliberately when asked for.
		if g.IsPrimary {
			if err := s.logins.Enqueue(ctx, tx, "guardian", guardian.ID, branchID); err != nil {
				return nil, err
			}
		}
	}

	// The student gets one too. In practice a young child has neither phone nor
	// email on record, so the job marks them skipped rather than creating an
	// account nobody can sign in to — the filter is the data, not an age rule
	// we would have to keep in step with each school's policy.
	if err := s.logins.Enqueue(ctx, tx, "student", studentID, branchID); err != nil {
		return nil, err
	}

	return s.repo.Get(ctx, tx, sessionID, studentID)
}

func (s *Service) Update(ctx context.Context, tx pgx.Tx, actor *httpx.Actor, id uuid.UUID, req UpdateRequest) (*Student, error) {
	if _, err := s.Get(ctx, tx, actor, id); err != nil {
		return nil, err
	}
	if err := s.repo.Update(ctx, tx, id, req); err != nil {
		if errors.Is(err, ErrNotFound) {
			return nil, httpx.ErrNotFound
		}
		if strings.Contains(err.Error(), "invalid input syntax for type date") {
			return nil, httpx.Invalid("Dates must be YYYY-MM-DD", nil)
		}
		return nil, err
	}
	return s.Get(ctx, tx, actor, id)
}

// Transfer changes a student's section within the current session. Promotion to
// the next session is a separate operation (R5) — this is the mid-year move.
func (s *Service) Transfer(ctx context.Context, tx pgx.Tx, actor *httpx.Actor, id uuid.UUID, req TransferRequest) (*Student, error) {
	st, err := s.Get(ctx, tx, actor, id)
	if err != nil {
		return nil, err
	}
	sessionID, err := activeSession(ctx, tx)
	if err != nil {
		return nil, err
	}

	classBranch, err := s.repo.ClassBranch(ctx, tx, req.ClassID)
	if errors.Is(err, ErrNotFound) {
		return nil, httpx.Invalid("Unknown class", map[string]string{"class_id": "not_found"})
	}
	if err != nil {
		return nil, err
	}
	if classBranch != st.BranchID {
		return nil, httpx.Invalid("That class belongs to a different branch",
			map[string]string{"class_id": "wrong_branch"})
	}
	ok, err := s.repo.SectionBelongsToClass(ctx, tx, req.ClassID, req.SectionID)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, httpx.Invalid("That section is not part of the selected class",
			map[string]string{"section_id": "wrong_class"})
	}

	if _, err := s.repo.Enroll(ctx, tx, id, sessionID, req.ClassID, req.SectionID, req.RollNo); err != nil {
		if strings.Contains(err.Error(), "enrollments_roll_uniq") {
			return nil, httpx.NewError(http.StatusConflict, "roll_no_taken",
				"That roll number is already used in this section")
		}
		return nil, err
	}
	return s.Get(ctx, tx, actor, id)
}

func (s *Service) ListGuardians(ctx context.Context, tx pgx.Tx, actor *httpx.Actor, studentID uuid.UUID) ([]Guardian, error) {
	if _, err := s.Get(ctx, tx, actor, studentID); err != nil {
		return nil, err
	}
	return s.repo.ListGuardians(ctx, tx, studentID)
}

func (s *Service) AddGuardian(ctx context.Context, tx pgx.Tx, actor *httpx.Actor, studentID uuid.UUID, req GuardianRequest) (*Guardian, error) {
	st, err := s.Get(ctx, tx, actor, studentID)
	if err != nil {
		return nil, err
	}
	guardian, err := s.repo.AddGuardian(ctx, tx, studentID, req)
	if err != nil {
		return nil, err
	}
	// Same rule as admission: the primary guardian is the one who gets the app.
	// A guardian added here is often exactly the correction that fixes a student
	// whose admission left them with no contactable adult.
	if req.IsPrimary {
		if err := s.logins.Enqueue(ctx, tx, "guardian", guardian.ID, st.BranchID); err != nil {
			return nil, err
		}
	}
	return guardian, nil
}
