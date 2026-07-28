package session

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/school-erp/backend/internal/httpx"
	"github.com/school-erp/backend/internal/middleware"
)

type Handler struct{ svc *Service }

func NewHandler(s *Service) *Handler { return &Handler{svc: s} }

func (h *Handler) Routes(g *gin.RouterGroup) {
	g.GET("/sessions", middleware.RequirePermission("session.read"), h.List)
	g.GET("/sessions/active", middleware.RequirePermission("session.read"), h.Active)
	g.POST("/sessions", middleware.RequirePermission("session.manage"), h.Create)
	g.POST("/sessions/:id/activate", middleware.RequirePermission("session.manage"), h.Activate)
}

func (h *Handler) List(c *gin.Context) {
	out, err := h.svc.List(c.Request.Context(), httpx.Tx(c))
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, out)
}

func (h *Handler) Active(c *gin.Context) {
	out, err := h.svc.Active(c.Request.Context(), httpx.Tx(c))
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	if out == nil {
		// A distinct code so the UI can show "set up your session" rather than a
		// generic not-found — this is the expected state of a brand-new school.
		httpx.Fail(c, httpx.NewError(http.StatusNotFound, "no_active_session",
			"No academic session is active. Create one before adding classes or students."))
		return
	}
	httpx.OK(c, out)
}

func (h *Handler) Create(c *gin.Context) {
	var req CreateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.Fail(c, httpx.Invalid("Invalid request body", nil))
		return
	}
	out, err := h.svc.Create(c.Request.Context(), httpx.Tx(c), req)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.Created(c, out)
}

func (h *Handler) Activate(c *gin.Context) {
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		httpx.Fail(c, httpx.Invalid("Invalid session id", nil))
		return
	}
	out, err := h.svc.Activate(c.Request.Context(), httpx.Tx(c), id)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, out)
}
