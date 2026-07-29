package notice

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/school-erp/backend/internal/httpx"
)

var errNoSession = httpx.NewError(http.StatusConflict, "no_active_session",
	"No academic session is active. Create one before posting notices.")

// Queue is the narrow slice of the job system this module needs. Declared here
// rather than importing the worker package so the module stays testable and the
// dependency arrow points inward.
type Queue interface {
	DispatchNotifications(ctx context.Context, tenantID uuid.UUID) error
}

type Service struct {
	repo  *Repository
	queue Queue
}

func NewService(r *Repository, q Queue) *Service { return &Service{repo: r, queue: q} }

func activeSession(ctx context.Context, tx pgx.Tx) (uuid.UUID, error) {
	var id uuid.UUID
	err := tx.QueryRow(ctx, `SELECT id FROM academic_sessions WHERE is_active`).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, errNoSession
	}
	return id, err
}

// List returns the management view to anyone who can manage notices, and the
// addressed-to-me view to everyone else. Two shapes from one route because they
// are the same object; a parent simply never sees a draft.
func (s *Service) List(ctx context.Context, tx pgx.Tx, actor *httpx.Actor, status string) ([]Notice, error) {
	if _, canManage := actor.Can("notice.manage"); canManage && !httpx.IsOwnScope(actor, "notice.manage") {
		out, err := s.repo.ListAuthored(ctx, tx, httpx.BranchFilter(actor, "notice.manage"), status)
		if err != nil {
			return nil, err
		}
		for i := range out {
			if out[i].Targets, err = s.repo.Targets(ctx, tx, out[i].ID); err != nil {
				return nil, err
			}
		}
		return out, nil
	}

	audience, err := s.repo.ResolveAudience(ctx, tx, actor.UserID, actor.RoleKey,
		httpx.BranchFilter(actor, "notice.read"))
	if err != nil {
		return nil, err
	}
	return s.repo.ListForReader(ctx, tx, actor.UserID, audience)
}

func (s *Service) Get(ctx context.Context, tx pgx.Tx, actor *httpx.Actor, id uuid.UUID) (*Notice, error) {
	n, err := s.repo.Get(ctx, tx, id)
	if errors.Is(err, ErrNotFound) {
		return nil, httpx.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if scoped := httpx.BranchFilter(actor, "notice.read"); scoped != nil && *scoped != n.BranchID {
		return nil, httpx.ErrNotFound
	}
	// A draft is visible only to people who can manage notices; to everyone else
	// it does not exist yet.
	if n.Status != "published" {
		if _, ok := actor.Can("notice.manage"); !ok {
			return nil, httpx.ErrNotFound
		}
	}
	if n.Targets, err = s.repo.Targets(ctx, tx, n.ID); err != nil {
		return nil, err
	}
	return n, nil
}

func (s *Service) Create(ctx context.Context, tx pgx.Tx, actor *httpx.Actor, req CreateRequest) (*Notice, error) {
	if err := validateTargets(req.Targets); err != nil {
		return nil, err
	}
	sessionID, err := activeSession(ctx, tx)
	if err != nil {
		return nil, err
	}

	branchID := uuid.Nil
	if scoped := httpx.BranchFilter(actor, "notice.manage"); scoped != nil {
		branchID = *scoped
	} else if req.BranchID != nil {
		branchID = *req.BranchID
	} else {
		return nil, httpx.Invalid("branch_id is required for school-wide users",
			map[string]string{"branch_id": "required"})
	}

	return s.repo.Create(ctx, tx, branchID, sessionID, actor.UserID, req)
}

func (s *Service) Update(ctx context.Context, tx pgx.Tx, actor *httpx.Actor, id uuid.UUID, req UpdateRequest) (*Notice, error) {
	n, err := s.Get(ctx, tx, actor, id)
	if err != nil {
		return nil, err
	}
	// Editing a published notice would change what a parent sees without
	// changing what was already pushed to their phone. Archive and repost.
	if n.Status == "published" {
		return nil, httpx.NewError(http.StatusConflict, "already_published",
			"A published notice cannot be edited. Archive it and post a new one.")
	}
	if len(req.Targets) > 0 {
		if err := validateTargets(req.Targets); err != nil {
			return nil, err
		}
		if err := s.repo.ReplaceTargets(ctx, tx, id, req.Targets); err != nil {
			return nil, err
		}
	}
	if err := s.repo.Update(ctx, tx, id, req); err != nil {
		if errors.Is(err, ErrNotFound) {
			return nil, httpx.ErrNotFound
		}
		return nil, err
	}
	return s.Get(ctx, tx, actor, id)
}

// Publish is the irreversible step, which is why it has its own permission.
//
// The outbox rows are written in the caller's transaction; the dispatch job is
// only enqueued after it commits. Do it the other way round and a rolled-back
// publish still wakes a worker that finds nothing, or worse, finds half a
// fan-out.
func (s *Service) Publish(ctx context.Context, tx pgx.Tx, actor *httpx.Actor, id uuid.UUID, req PublishRequest) (*PublishResult, error) {
	n, err := s.Get(ctx, tx, actor, id)
	if err != nil {
		return nil, err
	}
	if n.Status == "published" {
		return nil, httpx.NewError(http.StatusConflict, "already_published",
			"This notice has already been published")
	}

	if req.PublishAt != "" {
		at, err := time.Parse(time.RFC3339, req.PublishAt)
		if err != nil {
			return nil, httpx.Invalid("publish_at must be an RFC3339 timestamp",
				map[string]string{"publish_at": "format"})
		}
		if at.Before(time.Now()) {
			return nil, httpx.Invalid("publish_at is in the past",
				map[string]string{"publish_at": "past"})
		}
		if err := s.repo.SetStatus(ctx, tx, id, "scheduled", at, actor.UserID); err != nil {
			return nil, err
		}
		return &PublishResult{NoticeID: id, Status: "scheduled"}, nil
	}

	recipients, err := s.repo.Recipients(ctx, tx, id, n.BranchID)
	if err != nil {
		return nil, err
	}
	queued, err := s.repo.Enqueue(ctx, tx, n.BranchID, n, recipients)
	if err != nil {
		return nil, err
	}
	if err := s.repo.SetStatus(ctx, tx, id, "published", nil, actor.UserID); err != nil {
		return nil, err
	}

	return &PublishResult{
		NoticeID: id, Status: "published", Recipients: queued, Queued: queued > 0,
	}, nil
}

// AfterPublish is called once the request transaction has committed. Enqueue
// failures are not returned: the rows are already in the outbox, and the next
// dispatch tick picks them up regardless.
func (s *Service) AfterPublish(ctx context.Context, actor *httpx.Actor) {
	if s.queue == nil || actor.TenantID == nil {
		return
	}
	_ = s.queue.DispatchNotifications(ctx, *actor.TenantID)
}

func (s *Service) MarkRead(ctx context.Context, tx pgx.Tx, actor *httpx.Actor, id uuid.UUID) error {
	if _, err := s.Get(ctx, tx, actor, id); err != nil {
		return err
	}
	return s.repo.MarkRead(ctx, tx, id, actor.UserID)
}

// ─── inbox ───────────────────────────────────────────────────────────────────

func (s *Service) Inbox(ctx context.Context, tx pgx.Tx, actor *httpx.Actor, limit int) ([]Notification, error) {
	if limit < 1 || limit > 100 {
		limit = 50
	}
	return s.repo.Inbox(ctx, tx, actor.UserID, limit)
}

func (s *Service) UnreadCount(ctx context.Context, tx pgx.Tx, actor *httpx.Actor) (int, error) {
	return s.repo.UnreadCount(ctx, tx, actor.UserID)
}

func (s *Service) MarkNotificationRead(ctx context.Context, tx pgx.Tx, actor *httpx.Actor, id uuid.UUID) error {
	err := s.repo.MarkNotificationRead(ctx, tx, id, actor.UserID)
	if errors.Is(err, ErrNotFound) {
		return httpx.ErrNotFound
	}
	return err
}

func (s *Service) RegisterDevice(ctx context.Context, tx pgx.Tx, actor *httpx.Actor, req DeviceRequest) error {
	return s.repo.RegisterDevice(ctx, tx, actor.UserID, req)
}

func (s *Service) ForgetDevice(ctx context.Context, tx pgx.Tx, token string) error {
	return s.repo.ForgetDevice(ctx, tx, token)
}

// ─── validation ──────────────────────────────────────────────────────────────

// validateTargets enforces the shape the CHECK constraint also enforces, so a
// bad request is a 422 with a field name rather than a 500 with an SQLSTATE.
//
// Role targets are restricted to the three audiences the tenant schema can
// resolve without reaching into the control database — see Repository.Recipients
// for why that restriction is architectural rather than lazy.
func validateTargets(targets []Target) error {
	if len(targets) == 0 {
		return httpx.Invalid("A notice needs at least one audience",
			map[string]string{"targets": "required"})
	}
	for _, t := range targets {
		switch t.TargetType {
		case "all":
			// nothing else required
		case "role":
			if t.RoleKey == nil {
				return httpx.Invalid("role targets need a role_key",
					map[string]string{"targets": "role_key"})
			}
			switch *t.RoleKey {
			case "student", "parent", "staff":
			default:
				return httpx.Invalid(
					"Only student, parent and staff can be addressed as a role. "+
						"Use a class, section or individual target instead.",
					map[string]string{"targets": "role_key"})
			}
		case "class", "section", "student", "staff":
			if t.TargetID == nil {
				return httpx.Invalid(t.TargetType+" targets need a target_id",
					map[string]string{"targets": "target_id"})
			}
		default:
			return httpx.Invalid("Unknown target type "+t.TargetType,
				map[string]string{"targets": "target_type"})
		}
	}
	return nil
}
