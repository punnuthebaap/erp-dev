package router

import (
	"log/slog"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/school-erp/backend/internal/config"
	"github.com/school-erp/backend/internal/httpx"
	"github.com/school-erp/backend/internal/middleware"
	"github.com/school-erp/backend/internal/modules/auth"
	"github.com/school-erp/backend/internal/modules/tenant"
)

type Deps struct {
	Cfg     *config.Config
	Log     *slog.Logger
	Auth    *middleware.Auth
	Auditor *middleware.Auditor

	AuthHandler   *auth.Handler
	TenantHandler *tenant.Handler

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
	_ = r.SetTrustedProxies([]string{"127.0.0.1", "10.0.0.0/8", "172.16.0.0/12"})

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
