// Package worker makes background jobs tenant-aware.
//
// The R0 worker could not touch a school's data at all: it had a Redis connection
// and nothing else. Every job that matters — absence alerts, notice fan-out, bulk
// imports, partition maintenance — needs to run inside one specific school's
// schema, and getting that wrong is a cross-tenant data leak rather than a bug.
//
// So the schema is never a handler's decision. A task carries a tenant_id in its
// envelope; Runtime.Tenant resolves it, opens the same kind of pinned transaction
// the HTTP middleware opens, and hands the handler a pgx.Tx it cannot widen.
// A handler that never sees a pool cannot query the wrong one.
package worker

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"github.com/jackc/pgx/v5"

	"github.com/school-erp/backend/internal/platform/database"
)

// Queue names. Weights live in cmd/worker; these are the only valid values.
const (
	QueueCritical = "critical"
	QueueDefault  = "default"
	QueueLow      = "low"
)

// Envelope wraps every tenant-scoped task. Data stays raw so each task type
// decodes its own payload after the tenant is already resolved.
type Envelope struct {
	TenantID uuid.UUID       `json:"tenant_id"`
	Data     json.RawMessage `json:"data"`
}

// Ctx is what a tenant task handler receives. Tx is already pinned to the
// school's schema; committing and rolling back are Runtime's job, not the
// handler's.
type Ctx struct {
	TenantID uuid.UUID
	Schema   string
	Slug     string
	Tx       pgx.Tx
	Log      *slog.Logger
}

// Bind decodes the task's own payload into v.
func (c Ctx) Bind(data json.RawMessage, v any) error {
	if len(data) == 0 {
		return nil
	}
	return json.Unmarshal(data, v)
}

// ─── enqueuing ───────────────────────────────────────────────────────────────

type Client struct{ c *asynq.Client }

func NewClient(redisAddr, password string, db int) *Client {
	return &Client{c: asynq.NewClient(asynq.RedisClientOpt{
		Addr: redisAddr, Password: password, DB: db,
	})}
}

func (c *Client) Close() error { return c.c.Close() }

// Enqueue schedules a tenant-scoped task. Callers pass their own payload; the
// tenant id is attached here so no call site can forget it.
func (c *Client) Enqueue(ctx context.Context, tenantID uuid.UUID, taskType string, payload any, opts ...asynq.Option) (string, error) {
	var raw json.RawMessage
	if payload != nil {
		b, err := json.Marshal(payload)
		if err != nil {
			return "", fmt.Errorf("marshal payload: %w", err)
		}
		raw = b
	}
	body, err := json.Marshal(Envelope{TenantID: tenantID, Data: raw})
	if err != nil {
		return "", err
	}
	info, err := c.c.EnqueueContext(ctx, asynq.NewTask(taskType, body), opts...)
	if err != nil {
		return "", err
	}
	return info.ID, nil
}

// ─── handling ────────────────────────────────────────────────────────────────

type Runtime struct {
	Tenants *database.TenantResolver
	Log     *slog.Logger
	// Timeout bounds a single job's transaction. Long-running jobs (a 5,000-row
	// import) must chunk rather than hold one transaction open for minutes —
	// an open transaction blocks VACUUM on every table it touched.
	Timeout time.Duration
}

// TenantFunc is what a tenant-scoped job actually implements.
type TenantFunc func(ctx context.Context, tc Ctx, data json.RawMessage) error

// Tenant adapts a TenantFunc into an asynq handler: unwrap → resolve → begin →
// run → commit. A returned error rolls back and lets asynq retry, so handlers
// must be idempotent — asynq guarantees at-least-once, never exactly-once.
func (r *Runtime) Tenant(name string, fn TenantFunc) asynq.HandlerFunc {
	return func(ctx context.Context, t *asynq.Task) error {
		var env Envelope
		if err := json.Unmarshal(t.Payload(), &env); err != nil {
			// Malformed payload will never succeed. SkipRetry stops asynq burning
			// 25 attempts on a message that cannot parse.
			return fmt.Errorf("%s: bad envelope: %v: %w", name, err, asynq.SkipRetry)
		}
		if env.TenantID == uuid.Nil {
			return fmt.Errorf("%s: missing tenant_id: %w", name, asynq.SkipRetry)
		}

		tenant, pool, err := r.Tenants.Resolve(ctx, env.TenantID)
		if err != nil {
			// A deleted or suspended school is not a transient failure.
			if err == database.ErrTenantNotFound || err == database.ErrTenantInactive {
				r.Log.Warn("dropping task for unavailable tenant",
					"task", name, "tenant_id", env.TenantID, "reason", err)
				return fmt.Errorf("%s: %v: %w", name, err, asynq.SkipRetry)
			}
			return fmt.Errorf("%s: resolve tenant: %w", name, err)
		}

		timeout := r.Timeout
		if timeout <= 0 {
			timeout = 2 * time.Minute
		}
		ctx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()

		// uuid.Nil as the actor: jobs act as the system, and audit rows written
		// from here are attributable to the task, not to whoever happened to
		// trigger it. 'school' scope because a job serves the whole school.
		tx, err := database.BeginTenantTx(ctx, pool, tenant.SchemaName, uuid.Nil.String(), "school")
		if err != nil {
			return fmt.Errorf("%s: begin tx: %w", name, err)
		}
		defer func() { _ = tx.Rollback(ctx) }() // no-op after a successful commit

		log := r.Log.With("task", name, "tenant", tenant.Slug)
		started := time.Now()

		if err := fn(ctx, Ctx{
			TenantID: tenant.ID,
			Schema:   tenant.SchemaName,
			Slug:     tenant.Slug,
			Tx:       tx,
			Log:      log,
		}, env.Data); err != nil {
			log.Error("task failed", "error", err, "took", time.Since(started))
			return err
		}

		if err := tx.Commit(ctx); err != nil {
			return fmt.Errorf("%s: commit: %w", name, err)
		}
		log.Info("task done", "took", time.Since(started))
		return nil
	}
}

// FanOut runs fn once per active tenant, in its own transaction. Used by the
// nightly and monthly maintenance jobs, which are not triggered by any one
// school. One school failing must not stop the rest, so errors are collected
// rather than returned on the first failure.
func (r *Runtime) FanOut(ctx context.Context, name string, fn TenantFunc) error {
	tenants, err := r.Tenants.All(ctx)
	if err != nil {
		return err
	}
	var failed int
	for _, t := range tenants {
		if t.Status != "active" {
			continue
		}
		if err := r.runOne(ctx, name, t, fn); err != nil {
			failed++
			r.Log.Error("fan-out failed for tenant", "task", name, "tenant", t.Slug, "error", err)
		}
	}
	if failed > 0 {
		return fmt.Errorf("%s: %d of %d tenants failed", name, failed, len(tenants))
	}
	return nil
}

func (r *Runtime) runOne(ctx context.Context, name string, t database.Tenant, fn TenantFunc) error {
	pool, err := r.Tenants.Cluster().PoolFor(ctx, t.DSN, 4, 1)
	if err != nil {
		return err
	}
	timeout := r.Timeout
	if timeout <= 0 {
		timeout = 2 * time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	tx, err := database.BeginTenantTx(ctx, pool, t.SchemaName, uuid.Nil.String(), "school")
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if err := fn(ctx, Ctx{
		TenantID: t.ID, Schema: t.SchemaName, Slug: t.Slug, Tx: tx,
		Log: r.Log.With("task", name, "tenant", t.Slug),
	}, nil); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
