package router

import (
	"log/slog"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/school-erp/backend/internal/config"
	"github.com/school-erp/backend/internal/httpx"
	"github.com/school-erp/backend/internal/middleware"
	"github.com/school-erp/backend/internal/modules/academics"
	"github.com/school-erp/backend/internal/modules/attendance"
	"github.com/school-erp/backend/internal/modules/auth"
	"github.com/school-erp/backend/internal/modules/fees"
	"github.com/school-erp/backend/internal/modules/imports"
	"github.com/school-erp/backend/internal/modules/notice"
	"github.com/school-erp/backend/internal/modules/payments"
	"github.com/school-erp/backend/internal/modules/session"
	"github.com/school-erp/backend/internal/modules/staff"
	"github.com/school-erp/backend/internal/modules/student"
	"github.com/school-erp/backend/internal/modules/tenant"
	"github.com/school-erp/backend/internal/modules/timetable"
)

type Deps struct {
	Cfg     *config.Config
	Log     *slog.Logger
	Auth    *middleware.Auth
	Auditor *middleware.Auditor

	AuthHandler       *auth.Handler
	TenantHandler     *tenant.Handler
	SessionHandler    *session.Handler
	AcademicsHandler  *academics.Handler
	StaffHandler      *staff.Handler
	StudentHandler    *student.Handler
	ImportsHandler    *imports.Handler
	AttendanceHandler *attendance.Handler
	FeesHandler       *fees.Handler
	NoticeHandler     *notice.Handler
	PaymentsHandler   *payments.Handler
	TimetableHandler  *timetable.Handler

	Health func() error
}

// New builds the middleware chain once, in one place. Three route groups exist
// and every future module registers into exactly one of them:
//
//	public       — no token (login, refresh, webhooks)
//	platform     — our console: authenticated, no school context
//	tenantScoped — school users: authenticated + tenant resolved + transaction open
func New(d Deps) *gin.Engine {
	if d.Cfg.App.IsProd() {
		gin.SetMode(gin.ReleaseMode)
	}

	r := gin.New()
	r.RedirectTrailingSlash = false

	// Whose X-Forwarded-For do we believe?
	//
	// Gin's default is "everyone", and a hardcoded RFC1918 list is barely better:
	// anything sharing the VPC could then forge a client IP, which would defeat
	// the per-IP login throttle (rotate the header, get unlimited password
	// attempts) and fill the audit log with attacker-chosen addresses.
	//
	// Empty TRUSTED_PROXIES means trust nothing — ClientIP falls back to the
	// socket's remote address, which cannot be forged. Set it to the load
	// balancer's CIDR in production, and nothing wider.
	if err := r.SetTrustedProxies(d.Cfg.App.TrustedProxies); err != nil {
		d.Log.Error("invalid TRUSTED_PROXIES, falling back to trusting nothing", "error", err)
		_ = r.SetTrustedProxies(nil)
	}

	r.Use(
		middleware.RequestID(),
		middleware.Recovery(d.Log),
		middleware.Logging(d.Log),
		middleware.CORS(corsOrigins(d.Cfg)),
		d.Auditor.Middleware(),
	)

	r.GET("/healthz", func(c *gin.Context) { c.String(http.StatusOK, "ok") })
	r.GET("/readyz", func(c *gin.Context) {
		if err := d.Health(); err != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"status": "degraded", "error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"status": "ok"})
	})

	v1 := r.Group("/api/v1")

	public := v1.Group("")
	platform := v1.Group("", d.Auth.RequireAuth(), middleware.RequirePlatformAdmin())
	protected := v1.Group("", d.Auth.RequireAuth(), d.Auth.ResolveTenant())
	tenantScoped := v1.Group("", d.Auth.RequireAuth(), d.Auth.ResolveTenant(), d.Auth.TenantTx())

	d.AuthHandler.Routes(public, protected)
	d.TenantHandler.Routes(platform, tenantScoped)

	// R1. Every module registers into tenantScoped and gates its own routes with
	// RequirePermission — the chain above is not repeated per module.
	d.SessionHandler.Routes(tenantScoped)
	d.AcademicsHandler.Routes(tenantScoped)
	d.StaffHandler.Routes(tenantScoped)
	d.StudentHandler.Routes(tenantScoped)
	d.ImportsHandler.Routes(tenantScoped)

	// R2.
	d.AttendanceHandler.Routes(tenantScoped)
	d.NoticeHandler.Routes(tenantScoped)

	// R3.
	d.FeesHandler.Routes(tenantScoped)
	d.PaymentsHandler.Routes(tenantScoped)

	// R4.
	d.TimetableHandler.Routes(tenantScoped)

	// The gateway callback is the only route that opens a tenant transaction
	// without an authenticated user — a webhook carries no token. It resolves the
	// school from the URL slug and proves the caller with an HMAC against that
	// school's own secret, so it does its own middleware rather than reusing the
	// chain above.
	d.PaymentsHandler.PublicRoutes(public)

	r.NoRoute(func(c *gin.Context) { httpx.Fail(c, httpx.ErrNotFound) })
	return r
}

func corsOrigins(cfg *config.Config) []string {
	if !cfg.App.IsProd() {
		return []string{"*"}
	}
	// CORS_ORIGINS is a comma-separated allowlist in production.
	raw := strings.TrimSpace(envOr("CORS_ORIGINS", ""))
	if raw == "" {
		return nil
	}
	return strings.Split(raw, ",")
}
