package middleware

import (
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/school-erp/backend/internal/httpx"
	"github.com/school-erp/backend/internal/modules/rbac"
	"github.com/school-erp/backend/internal/platform/cache"
	"github.com/school-erp/backend/internal/platform/database"
	"github.com/school-erp/backend/pkg/jwtx"
)

type Auth struct {
	JWT     *jwtx.Manager
	Cache   *cache.Client
	Tenants *database.TenantResolver
	RBAC    *rbac.Service
	Log     *slog.Logger
}

// RequireAuth verifies the access token and checks the denylist. It does not
// touch Postgres — that is the point of putting tenant/branch/role in the claims.
func (a *Auth) RequireAuth() gin.HandlerFunc {
	return func(c *gin.Context) {
		raw := bearer(c)
		if raw == "" {
			httpx.Fail(c, httpx.ErrUnauthorized)
			return
		}

		claims, err := a.JWT.Parse(raw)
		if err != nil {
			httpx.Fail(c, httpx.ErrUnauthorized)
			return
		}

		denied, err := a.Cache.IsTokenDenied(c.Request.Context(), claims.ID)
		if err != nil {
			httpx.Fail(c, httpx.ErrInternal)
			return
		}
		if denied {
			httpx.Fail(c, httpx.NewError(http.StatusUnauthorized, "token_revoked", "Session has been revoked"))
			return
		}

		c.Set(httpx.CtxActor, &httpx.Actor{
			UserID:      claims.UserID,
			TenantID:    claims.TenantID,
			BranchID:    claims.BranchID,
			RoleID:      claims.RoleID,
			RoleKey:     claims.RoleKey,
			JTI:         claims.ID,
			Permissions: map[string]string{},
		})
		c.Next()
	}
}

// ResolveTenant maps the actor's tenant to a schema + pool and loads their
// permission set. Platform super-admins (no tenant) skip straight through.
func (a *Auth) ResolveTenant() gin.HandlerFunc {
	return func(c *gin.Context) {
		actor := httpx.MustActor(c)
		if actor.IsPlatformAdmin() {
			c.Next()
			return
		}

		ctx := c.Request.Context()
		tenant, pool, err := a.Tenants.Resolve(ctx, *actor.TenantID)
		switch {
		case errors.Is(err, database.ErrTenantNotFound):
			httpx.Fail(c, httpx.ErrUnauthorized)
			return
		case errors.Is(err, database.ErrTenantInactive):
			httpx.Fail(c, httpx.NewError(http.StatusForbidden, "tenant_inactive", "This school's account is not active"))
			return
		case err != nil:
			httpx.Fail(c, httpx.ErrInternal)
			return
		}

		c.Set(httpx.CtxTenant, &httpx.TenantCtx{
			ID: tenant.ID, Slug: tenant.Slug, Schema: tenant.SchemaName, Name: tenant.Name,
		})

		if actor.RoleID != nil {
			perms, err := a.RBAC.PermissionsFor(ctx, pool, tenant.SchemaName, tenant.ID, *actor.RoleID)
			if err != nil {
				httpx.Fail(c, httpx.ErrInternal)
				return
			}
			actor.Permissions = perms
		}
		c.Next()
	}
}

// TenantTx opens one transaction per request, pinned to the tenant schema, and
// commits it only if the handler produced a 2xx. Any non-2xx or panic rolls back,
// so a partially applied multi-table write is not possible.
func (a *Auth) TenantTx() gin.HandlerFunc {
	return func(c *gin.Context) {
		actor := httpx.MustActor(c)
		tenant := httpx.GetTenant(c)
		if tenant == nil {
			httpx.Fail(c, httpx.NewError(http.StatusBadRequest, "tenant_required", "This endpoint requires a school context"))
			return
		}

		ctx := c.Request.Context()
		_, pool, err := a.Tenants.Resolve(ctx, tenant.ID)
		if err != nil {
			httpx.Fail(c, httpx.ErrInternal)
			return
		}

		scope := "school"
		if actor.BranchID != nil {
			scope = actor.BranchID.String()
		}

		tx, err := database.BeginTenantTx(ctx, pool, tenant.Schema, actor.UserID.String(), scope)
		if err != nil {
			httpx.Fail(c, httpx.ErrInternal)
			return
		}

		committed := false
		defer func() {
			if !committed {
				_ = tx.Rollback(ctx)
			}
		}()

		c.Set(httpx.CtxTx, tx)
		c.Next()

		if c.Writer.Status() < 400 && len(c.Errors) == 0 {
			if err := tx.Commit(ctx); err != nil {
				httpx.Fail(c, httpx.ErrInternal)
				return
			}
			committed = true

			// Side effects that must not happen for a rolled-back request:
			// enqueuing a notification fan-out, invalidating a cache, calling a
			// gateway. Panics are contained — the response is already written and
			// the data is already durable, so a failed side effect must not turn
			// a successful request into a 500.
			if v, ok := c.Get(httpx.CtxAfterCommit); ok {
				if fn, ok := v.(func()); ok {
					func() {
						defer func() {
							if r := recover(); r != nil {
								a.Log.Error("after-commit hook panicked", "panic", r,
									"path", c.Request.URL.Path)
							}
						}()
						fn()
					}()
				}
			}
		}
	}
}

// RequirePermission gates a route on a permission code. The resulting scope is
// left on the actor so repositories can narrow their queries (own/branch/school).
func RequirePermission(code string) gin.HandlerFunc {
	return func(c *gin.Context) {
		actor := httpx.MustActor(c)
		if actor.IsPlatformAdmin() {
			c.Next()
			return
		}
		if _, ok := actor.Can(code); !ok {
			httpx.Fail(c, httpx.ErrForbidden)
			return
		}
		c.Next()
	}
}

// RequireAnyPermission passes when the actor holds at least one of the codes.
//
// For routes that more than one permission legitimately reaches. The attendance
// summary is the motivating case: a class teacher gets there through
// attendance.read (their own sections) and the accounts office through
// attendance.report (every section, no marking rights). Gating on one of them
// alone makes the other grant dead — which is what it did, silently, until the
// role matrix was checked row by row.
//
// The service still decides how much each caller sees; this only decides whether
// the request gets that far.
func RequireAnyPermission(codes ...string) gin.HandlerFunc {
	return func(c *gin.Context) {
		actor := httpx.MustActor(c)
		if actor.IsPlatformAdmin() {
			c.Next()
			return
		}
		for _, code := range codes {
			if _, ok := actor.Can(code); ok {
				c.Next()
				return
			}
		}
		httpx.Fail(c, httpx.ErrForbidden)
	}
}

// RequirePlatformAdmin restricts a route to us, not to school users.
func RequirePlatformAdmin() gin.HandlerFunc {
	return func(c *gin.Context) {
		if !httpx.MustActor(c).IsPlatformAdmin() {
			httpx.Fail(c, httpx.ErrForbidden)
			return
		}
		c.Next()
	}
}

func bearer(c *gin.Context) string {
	h := c.GetHeader("Authorization")
	if len(h) > 7 && strings.EqualFold(h[:7], "bearer ") {
		return strings.TrimSpace(h[7:])
	}
	return ""
}
