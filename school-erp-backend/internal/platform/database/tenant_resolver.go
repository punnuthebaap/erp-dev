package database

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrTenantNotFound = errors.New("tenant not found")
	ErrTenantInactive = errors.New("tenant is not active")
)

type Tenant struct {
	ID         uuid.UUID
	Name       string
	Slug       string
	SchemaName string
	DSN        string // empty = Pool tier (primary cluster)
	Status     string
}

// TenantResolver maps tenant_id -> (pool, schema). This indirection is the single
// most important thing in R0: promoting a school from Pool to Bridge or Silo tier
// later is an UPDATE on control.tenants, not a refactor.
type TenantResolver struct {
	cluster  *Cluster
	maxConns int32
	minConns int32

	mu   sync.RWMutex
	ttl  time.Duration
	seen map[uuid.UUID]cachedTenant
}

type cachedTenant struct {
	t   Tenant
	exp time.Time
}

func NewTenantResolver(c *Cluster, maxConns, minConns int32, ttl time.Duration) *TenantResolver {
	return &TenantResolver{
		cluster:  c,
		maxConns: maxConns,
		minConns: minConns,
		ttl:      ttl,
		seen:     make(map[uuid.UUID]cachedTenant),
	}
}

func (r *TenantResolver) Resolve(ctx context.Context, id uuid.UUID) (Tenant, *pgxpool.Pool, error) {
	t, err := r.lookup(ctx, id)
	if err != nil {
		return Tenant{}, nil, err
	}
	if t.Status != "active" {
		return Tenant{}, nil, ErrTenantInactive
	}
	pool, err := r.cluster.PoolFor(ctx, t.DSN, r.maxConns, r.minConns)
	if err != nil {
		return Tenant{}, nil, err
	}
	return t, pool, nil
}

func (r *TenantResolver) lookup(ctx context.Context, id uuid.UUID) (Tenant, error) {
	r.mu.RLock()
	if c, ok := r.seen[id]; ok && time.Now().Before(c.exp) {
		r.mu.RUnlock()
		return c.t, nil
	}
	r.mu.RUnlock()

	var t Tenant
	var dsn *string
	err := r.cluster.Primary().QueryRow(ctx, `
		SELECT id, name, slug, schema_name, dsn, status
		  FROM control.tenants
		 WHERE id = $1`, id,
	).Scan(&t.ID, &t.Name, &t.Slug, &t.SchemaName, &dsn, &t.Status)
	if errors.Is(err, pgx.ErrNoRows) {
		return Tenant{}, ErrTenantNotFound
	}
	if err != nil {
		return Tenant{}, err
	}
	if dsn != nil {
		t.DSN = *dsn
	}

	r.mu.Lock()
	r.seen[id] = cachedTenant{t: t, exp: time.Now().Add(r.ttl)}
	r.mu.Unlock()
	return t, nil
}

func (r *TenantResolver) Invalidate(id uuid.UUID) {
	r.mu.Lock()
	delete(r.seen, id)
	r.mu.Unlock()
}

// All returns every registered tenant — used by the migrate command to fan out.
func (r *TenantResolver) All(ctx context.Context) ([]Tenant, error) {
	rows, err := r.cluster.Primary().Query(ctx, `
		SELECT id, name, slug, schema_name, dsn, status
		  FROM control.tenants
		 WHERE status <> 'deleted'
		 ORDER BY created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Tenant
	for rows.Next() {
		var t Tenant
		var dsn *string
		if err := rows.Scan(&t.ID, &t.Name, &t.Slug, &t.SchemaName, &dsn, &t.Status); err != nil {
			return nil, err
		}
		if dsn != nil {
			t.DSN = *dsn
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (r *TenantResolver) Cluster() *Cluster { return r.cluster }
