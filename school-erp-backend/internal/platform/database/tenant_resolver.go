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

// ResolveBySlug is the same as Resolve but keyed on the public slug.
//
// It exists for one caller: the payment webhook. A gateway posts to a URL it was
// configured with and carries no token, so there is no actor to read a tenant id
// off — the slug in the URL is the only thing identifying the school. That is
// not treated as proof of anything: the request is then authenticated by an HMAC
// against *that school's own* webhook secret, so naming another school's slug
// simply fails the signature.
//
// Deliberately not cached by slug. Slug lookups happen only on webhooks, and a
// second cache keyed differently would be a second thing to invalidate when a
// school is renamed or suspended.
func (r *TenantResolver) ResolveBySlug(ctx context.Context, slug string) (Tenant, *pgxpool.Pool, error) {
	var (
		t   Tenant
		dsn *string
	)
	err := r.cluster.Primary().QueryRow(ctx, `
		SELECT id, name, slug, schema_name, dsn, status
		  FROM control.tenants
		 WHERE slug = $1`, slug,
	).Scan(&t.ID, &t.Name, &t.Slug, &t.SchemaName, &dsn, &t.Status)
	if errors.Is(err, pgx.ErrNoRows) {
		return Tenant{}, nil, ErrTenantNotFound
	}
	if err != nil {
		return Tenant{}, nil, err
	}
	if dsn != nil {
		t.DSN = *dsn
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
