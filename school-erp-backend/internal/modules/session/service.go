package session

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/school-erp/backend/internal/httpx"
)

type Service struct{ repo *Repository }

func NewService(r *Repository) *Service { return &Service{repo: r} }

func (s *Service) List(ctx context.Context, tx pgx.Tx) ([]Session, error) {
	return s.repo.List(ctx, tx)
}

func (s *Service) Active(ctx context.Context, tx pgx.Tx) (*Session, error) {
	return s.repo.Active(ctx, tx)
}

func (s *Service) Create(ctx context.Context, tx pgx.Tx, req CreateRequest) (*Session, error) {
	start, err := time.Parse("2006-01-02", req.StartDate)
	if err != nil {
		return nil, httpx.Invalid("start_date must be YYYY-MM-DD",
			map[string]string{"start_date": "invalid_date"})
	}
	end, err := time.Parse("2006-01-02", req.EndDate)
	if err != nil {
		return nil, httpx.Invalid("end_date must be YYYY-MM-DD",
			map[string]string{"end_date": "invalid_date"})
	}
	if !end.After(start) {
		return nil, httpx.Invalid("end_date must be after start_date",
			map[string]string{"end_date": "before_start"})
	}

	created, err := s.repo.Create(ctx, tx, req)
	if err != nil {
		if strings.Contains(err.Error(), "duplicate key") {
			return nil, httpx.NewError(http.StatusConflict, "session_exists",
				"A session with this name already exists")
		}
		return nil, err
	}

	if req.Activate {
		return s.repo.Activate(ctx, tx, created.ID)
	}
	return created, nil
}

func (s *Service) Activate(ctx context.Context, tx pgx.Tx, id uuid.UUID) (*Session, error) {
	out, err := s.repo.Activate(ctx, tx, id)
	if errors.Is(err, ErrNotFound) {
		return nil, httpx.ErrNotFound
	}
	return out, err
}
