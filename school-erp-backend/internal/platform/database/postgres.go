package database

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Cluster owns every physical Postgres pool the process talks to.
//
// Pool tier   → everything resolves to the primary pool, isolated by schema.
// Bridge tier → a school row carries its own DSN; we lazily open a pool for it.
// Silo tier   → same as Bridge, just a different VPC/instance behind the DSN.
//
// Handlers never see this type; they receive a pgx.Tx already bound to the
// correct pool + search_path by the tenant middleware.
type Cluster struct {
	primary *pgxpool.Pool

	mu    sync.RWMutex
	extra map[string]*pgxpool.Pool // dsn -> pool
}

func NewCluster(ctx context.Context, dsn string, maxConns, minConns int32) (*Cluster, error) {
	pool, err := open(ctx, dsn, maxConns, minConns)
	if err != nil {
		return nil, err
	}
	return &Cluster{primary: pool, extra: make(map[string]*pgxpool.Pool)}, nil
}

func open(ctx context.Context, dsn string, maxConns, minConns int32) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("parse dsn: %w", err)
	}

	cfg.MaxConns = maxConns
	cfg.MinConns = minConns
	cfg.MaxConnLifetime = time.Hour
	cfg.MaxConnIdleTime = 30 * time.Minute
	cfg.HealthCheckPeriod = time.Minute

	// CRITICAL: schema-per-tenant + pgx's implicit prepared-statement cache is a
	// correctness bug waiting to happen. The cache is keyed on SQL text, so the
	// same statement prepared while search_path=school_a can be reused when
	// search_path=school_b and will still read school_a's tables. QueryExecModeExec
	// disables implicit preparation. The cost is one extra round trip per query;
	// the alternative is cross-tenant data leakage.
	cfg.ConnConfig.DefaultQueryExecMode = pgx.QueryExecModeExec
	cfg.ConnConfig.StatementCacheCapacity = 0
	cfg.ConnConfig.DescriptionCacheCapacity = 0

	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("open pool: %w", err)
	}

	pingCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := pool.Ping(pingCtx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("ping: %w", err)
	}
	return pool, nil
}

// Primary is the control-schema pool. Auth, tenant registry and billing use it.
func (c *Cluster) Primary() *pgxpool.Pool { return c.primary }

// PoolFor returns the pool serving a given DSN, opening it on first use.
// An empty dsn means "the primary pool" (Pool tier).
func (c *Cluster) PoolFor(ctx context.Context, dsn string, maxConns, minConns int32) (*pgxpool.Pool, error) {
	if dsn == "" {
		return c.primary, nil
	}

	c.mu.RLock()
	p, ok := c.extra[dsn]
	c.mu.RUnlock()
	if ok {
		return p, nil
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if p, ok := c.extra[dsn]; ok {
		return p, nil
	}
	p, err := open(ctx, dsn, maxConns, minConns)
	if err != nil {
		return nil, err
	}
	c.extra[dsn] = p
	return p, nil
}

func (c *Cluster) Close() {
	c.primary.Close()
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, p := range c.extra {
		p.Close()
	}
}

// BeginTenantTx opens a transaction pinned to a tenant schema. search_path is set
// with SET LOCAL so it is scoped to this transaction and reverts on commit/rollback
// even though the connection returns to a shared pool.
//
// app.branch_ids and app.user_id are set as transaction-local GUCs so Postgres RLS
// policies can enforce branch scoping without every repository remembering a WHERE.
func BeginTenantTx(ctx context.Context, pool *pgxpool.Pool, schema string, userID string, branchScope string) (pgx.Tx, error) {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return nil, err
	}

	// schema is validated against the tenant registry before we get here; it is
	// never user input. Quoted anyway.
	if _, err := tx.Exec(ctx, fmt.Sprintf("SET LOCAL search_path TO %s, public", pgx.Identifier{schema}.Sanitize())); err != nil {
		_ = tx.Rollback(ctx)
		return nil, fmt.Errorf("set search_path: %w", err)
	}
	if _, err := tx.Exec(ctx, "SELECT set_config('app.user_id', $1, true)", userID); err != nil {
		_ = tx.Rollback(ctx)
		return nil, err
	}
	if _, err := tx.Exec(ctx, "SELECT set_config('app.branch_scope', $1, true)", branchScope); err != nil {
		_ = tx.Rollback(ctx)
		return nil, err
	}
	return tx, nil
}
