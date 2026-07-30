package staff

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/school-erp/backend/internal/httpx"
)

// LoginQueue records that a staff member should be given a login. An interface
// rather than the identity module itself: the queue row is the only part that
// can be written in this transaction, because the login lives in another
// database. See tenant/000009.
type LoginQueue interface {
	Enqueue(ctx context.Context, tx pgx.Tx, subjectType string, subjectID, branchID uuid.UUID) error
	// ProvisionLogins asks the worker to drain the queue now, so a new teacher
	// can sign in immediately rather than after the ten-minute tick.
	ProvisionLogins(ctx context.Context, tenantID uuid.UUID) error
}

type Service struct {
	repo   *Repository
	logins LoginQueue
}

func NewService(r *Repository, q LoginQueue) *Service {
	return &Service{repo: r, logins: q}
}

// AfterWrite runs once the request transaction has committed. The enqueue
// failure is swallowed on purpose: the queue row is durable and the tick is the
// safety net.
func (s *Service) AfterWrite(ctx context.Context, actor *httpx.Actor) {
	if s.logins == nil || actor.TenantID == nil {
		return
	}
	_ = s.logins.ProvisionLogins(ctx, *actor.TenantID)
}

func (s *Service) List(ctx context.Context, tx pgx.Tx, actor *httpx.Actor, q ListQuery) ([]Staff, int64, error) {
	if q.Page < 1 {
		q.Page = 1
	}
	// Capped so a client cannot ask for the entire roster in one response.
	if q.PerPage < 1 || q.PerPage > 200 {
		q.PerPage = 25
	}
	return s.repo.List(ctx, tx, httpx.BranchFilter(actor, "staff.read"), q)
}

func (s *Service) Get(ctx context.Context, tx pgx.Tx, actor *httpx.Actor, id uuid.UUID) (*Staff, error) {
	st, err := s.repo.Get(ctx, tx, id)
	if errors.Is(err, ErrNotFound) {
		return nil, httpx.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	// 404 rather than 403 for a record in another branch: a 403 would confirm
	// that this employee code exists somewhere in the school.
	if scoped := httpx.BranchFilter(actor, "staff.read"); scoped != nil && *scoped != st.BranchID {
		return nil, httpx.ErrNotFound
	}
	return st, nil
}

func (s *Service) Teachers(ctx context.Context, tx pgx.Tx, actor *httpx.Actor) ([]Lookup, error) {
	return s.repo.Teachers(ctx, tx, httpx.BranchFilter(actor, "staff.read"))
}

func (s *Service) Create(ctx context.Context, tx pgx.Tx, actor *httpx.Actor, req CreateRequest) (*Staff, error) {
	branchID := uuid.Nil
	if scoped := httpx.BranchFilter(actor, "staff.manage"); scoped != nil {
		// A branch user writes to their own branch; any branch_id they sent is
		// ignored rather than trusted.
		branchID = *scoped
	} else if req.BranchID != nil {
		branchID = *req.BranchID
	} else {
		return nil, httpx.Invalid("branch_id is required for school-wide users",
			map[string]string{"branch_id": "required"})
	}

	id, err := s.repo.Create(ctx, tx, branchID, req)
	if err != nil {
		switch {
		case strings.Contains(err.Error(), "duplicate key"):
			return nil, httpx.NewError(http.StatusConflict, "employee_code_taken",
				"That employee code is already in use")
		case strings.Contains(err.Error(), "invalid input syntax for type date"):
			return nil, httpx.Invalid("Dates must be YYYY-MM-DD", nil)
		case strings.Contains(err.Error(), "foreign key"):
			return nil, httpx.Invalid("Unknown department or designation", nil)
		}
		return nil, err
	}

	// A teacher who cannot sign in cannot take attendance, and attendance is the
	// one thing the whole school notices immediately. This is also what makes the
	// 'own' scope work at all: it resolves through staff.user_id.
	if err := s.logins.Enqueue(ctx, tx, "staff", id, branchID); err != nil {
		return nil, err
	}
	return s.repo.Get(ctx, tx, id)
}

func (s *Service) Update(ctx context.Context, tx pgx.Tx, actor *httpx.Actor, id uuid.UUID, req UpdateRequest) (*Staff, error) {
	// Re-check scope before writing: Get applies the branch filter, so this also
	// stops a branch user editing another campus's staff.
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
	return s.repo.Get(ctx, tx, id)
}
