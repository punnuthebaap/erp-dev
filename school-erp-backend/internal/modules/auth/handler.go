package auth

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/school-erp/backend/internal/httpx"
	"github.com/school-erp/backend/internal/platform/cache"
)

type Handler struct {
	svc   *Service
	cache *cache.Client
}

func NewHandler(s *Service, c *cache.Client) *Handler { return &Handler{svc: s, cache: c} }

// Routes registers public auth endpoints. Protected ones are registered by the
// router so the middleware chain stays declared in exactly one place.
func (h *Handler) Routes(public, protected *gin.RouterGroup) {
	public.POST("/auth/login", h.Login)
	public.POST("/auth/refresh", h.Refresh)

	protected.POST("/auth/logout", h.Logout)
	protected.POST("/auth/change-password", h.ChangePassword)
	protected.GET("/auth/me", h.Me)
}

func (h *Handler) Login(c *gin.Context) {
	var req LoginRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.Fail(c, httpx.Invalid("Invalid request body", nil))
		return
	}

	// Per-IP throttle on top of the per-account lockout: account lockout alone
	// lets an attacker spray one password across thousands of accounts.
	key := "login:ip:" + c.ClientIP()
	if n, err := h.cache.IncrWithTTL(c.Request.Context(), key, h.svc.cfg.Sec.LoginLockout); err == nil && n > int64(h.svc.cfg.Sec.LoginMaxAttempts*10) {
		httpx.Fail(c, httpx.NewError(http.StatusTooManyRequests, "rate_limited", "Too many attempts. Try again later."))
		return
	}

	resp, err := h.svc.Login(c.Request.Context(), req, clientInfo(c))
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, resp)
}

func (h *Handler) Refresh(c *gin.Context) {
	var req RefreshRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.Fail(c, httpx.Invalid("Invalid request body", nil))
		return
	}
	pair, err := h.svc.Refresh(c.Request.Context(), req, clientInfo(c))
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, pair)
}

func (h *Handler) Logout(c *gin.Context) {
	var req RefreshRequest
	_ = c.ShouldBindJSON(&req) // refresh token optional; absent means "log out everywhere"

	if err := h.svc.Logout(c.Request.Context(), httpx.MustActor(c), req.RefreshToken); err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.NoContent(c)
}

func (h *Handler) ChangePassword(c *gin.Context) {
	var req ChangePasswordRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.Fail(c, httpx.Invalid("Invalid request body", nil))
		return
	}
	if err := h.svc.ChangePassword(c.Request.Context(), httpx.MustActor(c), req); err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.NoContent(c)
}

func (h *Handler) Me(c *gin.Context) {
	resp, err := h.svc.Me(c.Request.Context(), httpx.MustActor(c), httpx.GetTenant(c))
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, resp)
}

func clientInfo(c *gin.Context) ClientInfo {
	return ClientInfo{UserAgent: c.Request.UserAgent(), IP: c.ClientIP()}
}
