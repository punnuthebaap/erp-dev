package middleware

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/school-erp/backend/internal/httpx"
)

// Auditor writes to control.audit_log off the request path. Audit must never add
// latency to a fee collection or block it if the log write fails; a dropped audit
// row is logged loudly rather than surfaced to the user.
type Auditor struct {
	pool *pgxpool.Pool
	log  *slog.Logger
	ch   chan entry
	done chan struct{}
}

type entry struct {
	tenantID   *uuid.UUID
	userID     *uuid.UUID
	action     string
	resource   string
	resourceID string
	status     int
	ip         string
	ua         string
}

func NewAuditor(pool *pgxpool.Pool, log *slog.Logger, buffer int) *Auditor {
	a := &Auditor{
		pool: pool,
		log:  log,
		ch:   make(chan entry, buffer),
		done: make(chan struct{}),
	}
	go a.run()
	return a
}

func (a *Auditor) run() {
	defer close(a.done)
	for e := range a.ch {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		_, err := a.pool.Exec(ctx, `
			INSERT INTO control.audit_log
				(tenant_id, user_id, action, resource, resource_id, status, ip, user_agent)
			VALUES ($1, $2, $3, $4, $5, $6, NULLIF($7,'')::inet, $8)`,
			e.tenantID, e.userID, e.action, e.resource, e.resourceID, e.status, e.ip, e.ua)
		cancel()
		if err != nil {
			a.log.Error("audit write failed", "action", e.action, "error", err)
		}
	}
}

func (a *Auditor) Close() {
	close(a.ch)
	<-a.done
}

// Middleware records every mutating request. Reads are not audited by default —
// at 180k students that would be the largest table in the system. Sensitive read
// endpoints opt in explicitly with Record().
func (a *Auditor) Middleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Next()

		switch c.Request.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
			return
		}

		actor := httpx.GetActor(c)
		e := entry{
			action:   actionFor(c),
			resource: c.FullPath(),
			status:   c.Writer.Status(),
			ip:       c.ClientIP(),
			ua:       c.Request.UserAgent(),
		}
		if actor != nil {
			e.userID = &actor.UserID
			e.tenantID = actor.TenantID
		}
		if id := c.Param("id"); id != "" {
			e.resourceID = id
		}

		select {
		case a.ch <- e:
		default:
			a.log.Warn("audit buffer full, entry dropped", "action", e.action)
		}
	}
}

// Record lets a handler log a domain event with a meaningful name, e.g.
// "fees.payment.recorded", instead of relying on the route path.
func (a *Auditor) Record(c *gin.Context, action, resource, resourceID string) {
	actor := httpx.GetActor(c)
	e := entry{
		action: action, resource: resource, resourceID: resourceID,
		status: c.Writer.Status(), ip: c.ClientIP(), ua: c.Request.UserAgent(),
	}
	if actor != nil {
		e.userID = &actor.UserID
		e.tenantID = actor.TenantID
	}
	select {
	case a.ch <- e:
	default:
		a.log.Warn("audit buffer full, entry dropped", "action", action)
	}
}

func actionFor(c *gin.Context) string {
	p := strings.Trim(c.FullPath(), "/")
	p = strings.ReplaceAll(p, "/", ".")
	return strings.ToLower(c.Request.Method) + "." + p
}
