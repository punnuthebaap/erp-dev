package session

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type Repository struct{}

func NewRepository() *Repository { return &Repository{} }

const cols = `id, name, start_date::text, end_date::text, is_active, created_at`

func scan(row pgx.Row) (*Session, error) {
	var s Session
	if err := row.Scan(&s.ID, &s.Name, &s.StartDate, &s.EndDate, &s.IsActive, &s.CreatedAt); err != nil {
		return nil, err
	}
	return &s, nil
}

func (r *Repository) List(ctx context.Context, tx pgx.Tx) ([]Session, error) {
	rows, err := tx.Query(ctx, `SELECT `+cols+` FROM academic_sessions ORDER BY start_date DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []Session{}
	for rows.Next() {
		s, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *s)
	}
	return out, rows.Err()
}

// Active returns nil (not an error) when no session is active — a school that
// has just been provisioned is in exactly that state.
func (r *Repository) Active(ctx context.Context, tx pgx.Tx) (*Session, error) {
	s, err := scan(tx.QueryRow(ctx, `SELECT `+cols+` FROM academic_sessions WHERE is_active`))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return s, err
}

func (r *Repository) Create(ctx context.Context, tx pgx.Tx, req CreateRequest) (*Session, error) {
	return scan(tx.QueryRow(ctx, `
		INSERT INTO academic_sessions (name, start_date, end_date)
		VALUES ($1, $2::date, $3::date)
		RETURNING `+cols, req.Name, req.StartDate, req.EndDate))
}

// Activate flips the active flag in ONE statement. Done as two (deactivate, then
// activate) the partial unique index would reject the second if the order ever
// slipped, and there would be an instant with no active session.
func (r *Repository) Activate(ctx context.Context, tx pgx.Tx, id uuid.UUID) (*Session, error) {
	if _, err := tx.Exec(ctx, `
		UPDATE academic_sessions
		   SET is_active = (id = $1), updated_at = now()
		 WHERE is_active OR id = $1`, id); err != nil {
		return nil, err
	}
	s, err := scan(tx.QueryRow(ctx, `SELECT `+cols+` FROM academic_sessions WHERE id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	return s, err
}

var ErrNotFound = errors.New("session not found")
