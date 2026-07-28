package academics

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/school-erp/backend/internal/httpx"
)

type Service struct{ repo *Repository }

func NewService(r *Repository) *Service { return &Service{repo: r} }

var errNoSession = httpx.NewError(http.StatusConflict, "no_active_session",
	"No academic session is active. Create one before adding classes.")

// resolveBranch decides which branch a write lands in.
//
// A branch-scoped user may only write to their own branch, and any branch_id
// they send is ignored rather than trusted — otherwise an Admin could create a
// class in a sibling campus by editing one field in the request.
func resolveBranch(actor *httpx.Actor, requested *uuid.UUID, perm string) (uuid.UUID, error) {
	if scoped := httpx.BranchFilter(actor, perm); scoped != nil {
		return *scoped, nil
	}
	// School-wide scope: the caller must say which branch they mean.
	if requested == nil {
		return uuid.Nil, httpx.Invalid("branch_id is required for school-wide users",
			map[string]string{"branch_id": "required"})
	}
	return *requested, nil
}

func activeSession(ctx context.Context, tx pgx.Tx) (uuid.UUID, error) {
	var id uuid.UUID
	err := tx.QueryRow(ctx, `SELECT id FROM academic_sessions WHERE is_active`).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, errNoSession
	}
	return id, err
}

// ─── classes ─────────────────────────────────────────────────────────────────

func (s *Service) ListClasses(ctx context.Context, tx pgx.Tx, actor *httpx.Actor, sessionID *uuid.UUID) ([]Class, error) {
	sid := uuid.Nil
	if sessionID != nil {
		sid = *sessionID
	} else {
		var err error
		if sid, err = activeSession(ctx, tx); err != nil {
			return nil, err
		}
	}
	return s.repo.ListClasses(ctx, tx, sid, httpx.BranchFilter(actor, "academics.read"))
}

func (s *Service) CreateClass(ctx context.Context, tx pgx.Tx, actor *httpx.Actor, req CreateClassRequest) (*Class, error) {
	branchID, err := resolveBranch(actor, req.BranchID, "academics.manage")
	if err != nil {
		return nil, err
	}

	sessionID := uuid.Nil
	if req.SessionID != nil {
		sessionID = *req.SessionID
	} else if sessionID, err = activeSession(ctx, tx); err != nil {
		return nil, err
	}

	class, err := s.repo.CreateClass(ctx, tx, branchID, sessionID, req)
	if err != nil {
		if strings.Contains(err.Error(), "duplicate key") {
			return nil, httpx.NewError(http.StatusConflict, "class_exists",
				"A class with this name already exists in this session")
		}
		return nil, err
	}

	// Sections created in the same transaction as the class: a class that exists
	// with no sections is not a useful intermediate state to leave behind.
	for _, sec := range req.Sections {
		created, err := s.repo.CreateSection(ctx, tx, class.ID, sec)
		if err != nil {
			if strings.Contains(err.Error(), "duplicate key") {
				return nil, httpx.NewError(http.StatusConflict, "section_exists",
					"Duplicate section name: "+sec.Name)
			}
			return nil, err
		}
		class.Sections = append(class.Sections, *created)
	}
	return class, nil
}

// ─── sections ────────────────────────────────────────────────────────────────

func (s *Service) ListSections(ctx context.Context, tx pgx.Tx, actor *httpx.Actor, classID uuid.UUID) ([]Section, error) {
	if err := s.assertClassInScope(ctx, tx, actor, classID, "academics.read"); err != nil {
		return nil, err
	}
	return s.repo.ListSections(ctx, tx, classID)
}

func (s *Service) CreateSection(ctx context.Context, tx pgx.Tx, actor *httpx.Actor, classID uuid.UUID, req CreateSectionRequest) (*Section, error) {
	if err := s.assertClassInScope(ctx, tx, actor, classID, "academics.manage"); err != nil {
		return nil, err
	}
	out, err := s.repo.CreateSection(ctx, tx, classID, req)
	if err != nil {
		if strings.Contains(err.Error(), "duplicate key") {
			return nil, httpx.NewError(http.StatusConflict, "section_exists",
				"A section with this name already exists in this class")
		}
		return nil, err
	}
	return out, nil
}

// assertClassInScope stops a branch user reaching a class in another campus by
// guessing its id. The tenant transaction already prevents crossing schools; this
// is the equivalent check one level down.
func (s *Service) assertClassInScope(ctx context.Context, tx pgx.Tx, actor *httpx.Actor, classID uuid.UUID, perm string) error {
	branchID, err := s.repo.ClassBranch(ctx, tx, classID)
	if errors.Is(err, ErrNotFound) {
		return httpx.ErrNotFound
	}
	if err != nil {
		return err
	}
	if scoped := httpx.BranchFilter(actor, perm); scoped != nil && *scoped != branchID {
		// Deliberately 404, not 403: confirming the class exists would leak the
		// structure of another branch.
		return httpx.ErrNotFound
	}
	return nil
}

// ─── subjects ────────────────────────────────────────────────────────────────

func (s *Service) ListSubjects(ctx context.Context, tx pgx.Tx, actor *httpx.Actor) ([]Subject, error) {
	return s.repo.ListSubjects(ctx, tx, httpx.BranchFilter(actor, "academics.read"))
}

func (s *Service) CreateSubject(ctx context.Context, tx pgx.Tx, actor *httpx.Actor, req CreateSubjectRequest) (*Subject, error) {
	branchID, err := resolveBranch(actor, req.BranchID, "academics.manage")
	if err != nil {
		return nil, err
	}
	out, err := s.repo.CreateSubject(ctx, tx, branchID, req)
	if err != nil {
		if strings.Contains(err.Error(), "duplicate key") {
			return nil, httpx.NewError(http.StatusConflict, "subject_exists",
				"A subject with this code already exists")
		}
		return nil, err
	}
	return out, nil
}

func (s *Service) AssignSubject(ctx context.Context, tx pgx.Tx, actor *httpx.Actor, classID uuid.UUID, req AssignSubjectRequest) error {
	if err := s.assertClassInScope(ctx, tx, actor, classID, "academics.manage"); err != nil {
		return err
	}
	if err := s.repo.AssignSubject(ctx, tx, classID, req); err != nil {
		if strings.Contains(err.Error(), "foreign key") {
			return httpx.Invalid("Unknown subject, teacher or section", nil)
		}
		return err
	}
	return nil
}
