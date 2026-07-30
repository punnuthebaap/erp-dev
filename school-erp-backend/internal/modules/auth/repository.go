package auth

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var ErrNoRows = errors.New("not found")

// Repository talks to the control schema only. Identity is cross-tenant by
// definition — we must find a user before we know which school they belong to.
type Repository struct{ pool *pgxpool.Pool }

func NewRepository(p *pgxpool.Pool) *Repository { return &Repository{pool: p} }

const userCols = `
	id, tenant_id, branch_id, role_id, role_key, email, phone, full_name,
	status, must_change_password, failed_attempts, locked_until, last_login_at, password_hash`

func scanUser(row pgx.Row) (*User, error) {
	var u User
	err := row.Scan(
		&u.ID, &u.TenantID, &u.BranchID, &u.RoleID, &u.RoleKey, &u.Email, &u.Phone, &u.FullName,
		&u.Status, &u.MustChangePassword, &u.FailedAttempts, &u.LockedUntil, &u.LastLoginAt, &u.PasswordHash,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNoRows
	}
	if err != nil {
		return nil, err
	}
	return &u, nil
}

func scanUsers(rows pgx.Rows) ([]*User, error) {
	defer rows.Close()
	var out []*User
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// FindCandidates returns every account matching an email or phone number.
//
// It returns a slice rather than one row because identifiers are unique per
// school, not globally: the same phone can be a parent at two schools. Which of
// them is logging in is decided by the password, and if that is still ambiguous,
// by the school code — neither of which the repository knows about.
//
// Platform admins (tenant_id IS NULL) are included; they are just another
// candidate whose school code happens to be the reserved PlatformCode.
func (r *Repository) FindCandidates(ctx context.Context, identifier string) ([]*User, error) {
	rows, err := r.pool.Query(ctx,
		`SELECT `+userCols+` FROM control.users
		  WHERE status <> 'deleted' AND (email = $1::citext OR phone = $1)
		  ORDER BY created_at`, identifier)
	if err != nil {
		return nil, err
	}
	return scanUsers(rows)
}

// FindCandidatesInTenant is FindCandidates anchored to one school. A NULL
// tenantID selects platform admins, which is what PlatformCode resolves to.
func (r *Repository) FindCandidatesInTenant(ctx context.Context, identifier string, tenantID *uuid.UUID) ([]*User, error) {
	rows, err := r.pool.Query(ctx,
		`SELECT `+userCols+` FROM control.users
		  WHERE status <> 'deleted' AND (email = $1::citext OR phone = $1)
		    AND tenant_id IS NOT DISTINCT FROM $2
		  ORDER BY created_at`, identifier, tenantID)
	if err != nil {
		return nil, err
	}
	return scanUsers(rows)
}

// TenantIDBySlug resolves a school code. Suspended and deleted schools are
// excluded here rather than after the password check, so a code for a school
// that cannot be logged into behaves exactly like a code that does not exist.
func (r *Repository) TenantIDBySlug(ctx context.Context, slug string) (uuid.UUID, error) {
	var id uuid.UUID
	err := r.pool.QueryRow(ctx,
		`SELECT id FROM control.tenants WHERE slug = $1 AND status = 'active'`, slug).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, ErrNoRows
	}
	return id, err
}

// SchoolChoicesFor builds the disambiguation list for school_code_required.
// Users with no tenant are the platform console, which has a name but no slug.
func (r *Repository) SchoolChoicesFor(ctx context.Context, users []*User) ([]SchoolChoice, error) {
	out := make([]SchoolChoice, 0, len(users))
	for _, u := range users {
		if u.TenantID == nil {
			out = append(out, SchoolChoice{Code: PlatformCode, Name: "Platform console"})
			continue
		}
		var code, name string
		if err := r.pool.QueryRow(ctx,
			`SELECT slug, name FROM control.tenants WHERE id = $1`, *u.TenantID).Scan(&code, &name); err != nil {
			return nil, err
		}
		out = append(out, SchoolChoice{Code: code, Name: name})
	}
	return out, nil
}

func (r *Repository) FindByID(ctx context.Context, id uuid.UUID) (*User, error) {
	return scanUser(r.pool.QueryRow(ctx,
		`SELECT `+userCols+` FROM control.users WHERE id = $1 AND status <> 'deleted'`, id))
}

func (r *Repository) RecordFailedLogin(ctx context.Context, userID uuid.UUID, maxAttempts int, lockout time.Duration) error {
	_, err := r.pool.Exec(ctx, `
		UPDATE control.users
		   SET failed_attempts = failed_attempts + 1,
		       locked_until = CASE WHEN failed_attempts + 1 >= $2 THEN now() + $3::interval ELSE locked_until END,
		       updated_at = now()
		 WHERE id = $1`, userID, maxAttempts, lockout.String())
	return err
}

func (r *Repository) RecordSuccessfulLogin(ctx context.Context, userID uuid.UUID) error {
	_, err := r.pool.Exec(ctx, `
		UPDATE control.users
		   SET failed_attempts = 0, locked_until = NULL, last_login_at = now(), updated_at = now()
		 WHERE id = $1`, userID)
	return err
}

func (r *Repository) UpdatePassword(ctx context.Context, userID uuid.UUID, hash string) error {
	_, err := r.pool.Exec(ctx, `
		UPDATE control.users
		   -- An 'invited' account becomes fully active the moment its holder
		   -- replaces the generated password. That is what the invitation was
		   -- for, so there is nothing further to accept.
		   SET password_hash = $2, must_change_password = false,
		       status = CASE WHEN status = 'invited' THEN 'active' ELSE status END,
		       updated_at = now()
		 WHERE id = $1`, userID, hash)
	return err
}

// ─── refresh tokens ───────────────────────────────────────────────────────────

func (r *Repository) StoreRefreshToken(ctx context.Context, userID, familyID uuid.UUID, hash string, expiresAt time.Time, ua, ip string) (uuid.UUID, error) {
	var id uuid.UUID
	err := r.pool.QueryRow(ctx, `
		INSERT INTO control.refresh_tokens (user_id, family_id, token_hash, expires_at, user_agent, ip)
		VALUES ($1, $2, $3, $4, NULLIF($5,''), NULLIF($6,'')::inet)
		RETURNING id`, userID, familyID, hash, expiresAt, ua, ip).Scan(&id)
	return id, err
}

func (r *Repository) FindRefreshToken(ctx context.Context, hash string) (*RefreshToken, error) {
	var t RefreshToken
	err := r.pool.QueryRow(ctx, `
		SELECT id, user_id, family_id, expires_at, revoked_at, replaced_by
		  FROM control.refresh_tokens WHERE token_hash = $1`, hash,
	).Scan(&t.ID, &t.UserID, &t.FamilyID, &t.ExpiresAt, &t.RevokedAt, &t.ReplacedBy)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNoRows
	}
	if err != nil {
		return nil, err
	}
	return &t, nil
}

func (r *Repository) RotateRefreshToken(ctx context.Context, oldID, userID, familyID uuid.UUID, newHash string, expiresAt time.Time, ua, ip string) (uuid.UUID, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return uuid.Nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var newID uuid.UUID
	if err := tx.QueryRow(ctx, `
		INSERT INTO control.refresh_tokens (user_id, family_id, token_hash, expires_at, user_agent, ip)
		VALUES ($1, $2, $3, $4, NULLIF($5,''), NULLIF($6,'')::inet)
		RETURNING id`, userID, familyID, newHash, expiresAt, ua, ip).Scan(&newID); err != nil {
		return uuid.Nil, err
	}
	if _, err := tx.Exec(ctx, `
		UPDATE control.refresh_tokens SET revoked_at = now(), replaced_by = $2 WHERE id = $1`,
		oldID, newID); err != nil {
		return uuid.Nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return uuid.Nil, err
	}
	return newID, nil
}

// RevokeFamily kills every token descended from one login. Called on logout and,
// critically, when a already-rotated token is presented again — the signature of
// a stolen token being replayed.
func (r *Repository) RevokeFamily(ctx context.Context, familyID uuid.UUID) error {
	_, err := r.pool.Exec(ctx, `
		UPDATE control.refresh_tokens SET revoked_at = now()
		 WHERE family_id = $1 AND revoked_at IS NULL`, familyID)
	return err
}

func (r *Repository) RevokeAllForUser(ctx context.Context, userID uuid.UUID) error {
	_, err := r.pool.Exec(ctx, `
		UPDATE control.refresh_tokens SET revoked_at = now()
		 WHERE user_id = $1 AND revoked_at IS NULL`, userID)
	return err
}
