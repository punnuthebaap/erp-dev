package tenant

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var ErrNoRows = errors.New("not found")

// ControlRepository handles the tenant registry and platform users.
type ControlRepository struct{ pool *pgxpool.Pool }

func NewControlRepository(p *pgxpool.Pool) *ControlRepository { return &ControlRepository{pool: p} }

func (r *ControlRepository) CreateSchool(ctx context.Context, name, slug, schemaName, email, phone string) (*School, error) {
	var s School
	err := r.pool.QueryRow(ctx, `
		INSERT INTO control.tenants (name, slug, schema_name, contact_email, contact_phone, status)
		VALUES ($1, $2, $3, NULLIF($4,''), NULLIF($5,''), 'provisioning')
		RETURNING id, name, slug, schema_name, tier, status, contact_email, contact_phone, created_at`,
		name, slug, schemaName, email, phone,
	).Scan(&s.ID, &s.Name, &s.Slug, &s.SchemaName, &s.Tier, &s.Status, &s.ContactEmail, &s.ContactPhone, &s.CreatedAt)
	return &s, err
}

func (r *ControlRepository) MarkActive(ctx context.Context, id uuid.UUID) error {
	_, err := r.pool.Exec(ctx,
		`UPDATE control.tenants SET status = 'active', updated_at = now() WHERE id = $1`, id)
	return err
}

// DeleteSchool is the rollback path when provisioning fails halfway.
func (r *ControlRepository) DeleteSchool(ctx context.Context, id uuid.UUID) error {
	_, err := r.pool.Exec(ctx, `DELETE FROM control.tenants WHERE id = $1`, id)
	return err
}

func (r *ControlRepository) ListSchools(ctx context.Context) ([]School, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT id, name, slug, schema_name, tier, status, contact_email, contact_phone, created_at
		  FROM control.tenants WHERE status <> 'deleted' ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []School
	for rows.Next() {
		var s School
		if err := rows.Scan(&s.ID, &s.Name, &s.Slug, &s.SchemaName, &s.Tier, &s.Status,
			&s.ContactEmail, &s.ContactPhone, &s.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func (r *ControlRepository) CreateUser(ctx context.Context, tenantID, branchID, roleID uuid.UUID, roleKey, name, email, phone, passwordHash string) (uuid.UUID, error) {
	var id uuid.UUID
	err := r.pool.QueryRow(ctx, `
		INSERT INTO control.users (tenant_id, branch_id, role_id, role_key, full_name, email, phone, password_hash, status)
		VALUES ($1, $2, $3, $4, $5, NULLIF($6,'')::citext, NULLIF($7,''), $8, 'active')
		RETURNING id`,
		tenantID, branchID, roleID, roleKey, name, email, phone, passwordHash,
	).Scan(&id)
	return id, err
}

// ─── tenant-schema queries (run inside the request transaction) ───────────────

type Repository struct{}

func NewRepository() *Repository { return &Repository{} }

func (r *Repository) CreateBranch(ctx context.Context, q pgx.Tx, req CreateBranchRequest, isPrimary bool) (*Branch, error) {
	var b Branch
	err := q.QueryRow(ctx, `
		INSERT INTO branches (name, code, address, city, state, pincode, phone, email, is_primary)
		VALUES ($1, $2, NULLIF($3,''), NULLIF($4,''), NULLIF($5,''), NULLIF($6,''), NULLIF($7,''), NULLIF($8,''), $9)
		RETURNING id, name, code, address, city, state, pincode, phone, email, is_primary, is_active, created_at`,
		req.Name, req.Code, req.Address, req.City, req.State, req.Pincode, req.Phone, req.Email, isPrimary,
	).Scan(&b.ID, &b.Name, &b.Code, &b.Address, &b.City, &b.State, &b.Pincode, &b.Phone,
		&b.Email, &b.IsPrimary, &b.IsActive, &b.CreatedAt)
	return &b, err
}

func (r *Repository) ListBranches(ctx context.Context, q pgx.Tx) ([]Branch, error) {
	rows, err := q.Query(ctx, `
		SELECT id, name, code, address, city, state, pincode, phone, email, is_primary, is_active, created_at
		  FROM branches ORDER BY is_primary DESC, name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Branch
	for rows.Next() {
		var b Branch
		if err := rows.Scan(&b.ID, &b.Name, &b.Code, &b.Address, &b.City, &b.State, &b.Pincode,
			&b.Phone, &b.Email, &b.IsPrimary, &b.IsActive, &b.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

func (r *Repository) ListRoles(ctx context.Context, q pgx.Tx) ([]Role, error) {
	rows, err := q.Query(ctx, `
		SELECT id, key, name, description, is_system FROM roles ORDER BY is_system DESC, name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Role
	for rows.Next() {
		var r Role
		if err := rows.Scan(&r.ID, &r.Key, &r.Name, &r.Description, &r.IsSystem); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// RoleIDByKey is needed during provisioning, before any request transaction exists.
func RoleIDByKey(ctx context.Context, pool *pgxpool.Pool, schema, key string) (uuid.UUID, error) {
	var id uuid.UUID
	err := pool.QueryRow(ctx,
		`SELECT id FROM `+pgx.Identifier{schema}.Sanitize()+`.roles WHERE key = $1`, key).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, ErrNoRows
	}
	return id, err
}
