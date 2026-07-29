package notice

import (
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/school-erp/backend/internal/httpx"
	"github.com/school-erp/backend/internal/middleware"
)

type Handler struct{ svc *Service }

func NewHandler(s *Service) *Handler { return &Handler{svc: s} }

func (h *Handler) Routes(g *gin.RouterGroup) {
	read := middleware.RequirePermission("notice.read")
	manage := middleware.RequirePermission("notice.manage")
	publish := middleware.RequirePermission("notice.publish")

	g.GET("/notices", read, h.List)
	g.POST("/notices", manage, h.Create)
	g.GET("/notices/:id", read, h.Get)
	g.PATCH("/notices/:id", manage, h.Update)
	g.POST("/notices/:id/publish", publish, h.Publish)
	g.POST("/notices/:id/read", read, h.MarkRead)

	// The inbox belongs to whoever is signed in, so it carries no permission:
	// every authenticated user has one, including a parent with no other rights.
	g.GET("/notifications", h.Inbox)
	g.GET("/notifications/unread-count", h.UnreadCount)
	g.POST("/notifications/:id/read", h.MarkNotificationRead)
	g.POST("/devices", h.RegisterDevice)
	g.DELETE("/devices/:token", h.ForgetDevice)
}

func (h *Handler) List(c *gin.Context) {
	out, err := h.svc.List(c.Request.Context(), httpx.Tx(c), httpx.MustActor(c), c.Query("status"))
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, out)
}

func (h *Handler) Get(c *gin.Context) {
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		httpx.Fail(c, httpx.Invalid("Invalid notice id", nil))
		return
	}
	out, err := h.svc.Get(c.Request.Context(), httpx.Tx(c), httpx.MustActor(c), id)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, out)
}

func (h *Handler) Create(c *gin.Context) {
	var req CreateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.Fail(c, httpx.Invalid("Invalid request body: "+err.Error(), nil))
		return
	}
	out, err := h.svc.Create(c.Request.Context(), httpx.Tx(c), httpx.MustActor(c), req)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.Created(c, out)
}

func (h *Handler) Update(c *gin.Context) {
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		httpx.Fail(c, httpx.Invalid("Invalid notice id", nil))
		return
	}
	var req UpdateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.Fail(c, httpx.Invalid("Invalid request body: "+err.Error(), nil))
		return
	}
	out, err := h.svc.Update(c.Request.Context(), httpx.Tx(c), httpx.MustActor(c), id, req)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, out)
}

func (h *Handler) Publish(c *gin.Context) {
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		httpx.Fail(c, httpx.Invalid("Invalid notice id", nil))
		return
	}
	var req PublishRequest
	// An empty body means "publish now", so a bind failure is not fatal.
	_ = c.ShouldBindJSON(&req)

	actor := httpx.MustActor(c)
	out, err := h.svc.Publish(c.Request.Context(), httpx.Tx(c), actor, id, req)
	if err != nil {
		httpx.Fail(c, err)
		return
	}

	// The dispatch job must not be enqueued until the outbox rows are committed.
	// The tenant middleware commits after the handler returns, so this is
	// deferred rather than called inline.
	c.Set(httpx.CtxAfterCommit, func() { h.svc.AfterPublish(c.Request.Context(), actor) })
	httpx.OK(c, out)
}

func (h *Handler) MarkRead(c *gin.Context) {
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		httpx.Fail(c, httpx.Invalid("Invalid notice id", nil))
		return
	}
	if err := h.svc.MarkRead(c.Request.Context(), httpx.Tx(c), httpx.MustActor(c), id); err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.NoContent(c)
}

func (h *Handler) Inbox(c *gin.Context) {
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "50"))
	out, err := h.svc.Inbox(c.Request.Context(), httpx.Tx(c), httpx.MustActor(c), limit)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, out)
}

func (h *Handler) UnreadCount(c *gin.Context) {
	n, err := h.svc.UnreadCount(c.Request.Context(), httpx.Tx(c), httpx.MustActor(c))
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, gin.H{"unread": n})
}

func (h *Handler) MarkNotificationRead(c *gin.Context) {
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		httpx.Fail(c, httpx.Invalid("Invalid notification id", nil))
		return
	}
	if err := h.svc.MarkNotificationRead(c.Request.Context(), httpx.Tx(c), httpx.MustActor(c), id); err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.NoContent(c)
}

func (h *Handler) RegisterDevice(c *gin.Context) {
	var req DeviceRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.Fail(c, httpx.Invalid("Invalid request body: "+err.Error(), nil))
		return
	}
	if err := h.svc.RegisterDevice(c.Request.Context(), httpx.Tx(c), httpx.MustActor(c), req); err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.NoContent(c)
}

func (h *Handler) ForgetDevice(c *gin.Context) {
	if err := h.svc.ForgetDevice(c.Request.Context(), httpx.Tx(c), c.Param("token")); err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.NoContent(c)
}
