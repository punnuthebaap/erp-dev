package academics

import (
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/school-erp/backend/internal/httpx"
	"github.com/school-erp/backend/internal/middleware"
)

type Handler struct{ svc *Service }

func NewHandler(s *Service) *Handler { return &Handler{svc: s} }

func (h *Handler) Routes(g *gin.RouterGroup) {
	read := middleware.RequirePermission("academics.read")
	manage := middleware.RequirePermission("academics.manage")

	g.GET("/classes", read, h.ListClasses)
	g.POST("/classes", manage, h.CreateClass)
	g.GET("/classes/:id/sections", read, h.ListSections)
	g.POST("/classes/:id/sections", manage, h.CreateSection)
	g.POST("/classes/:id/subjects", manage, h.AssignSubject)

	g.GET("/subjects", read, h.ListSubjects)
	g.POST("/subjects", manage, h.CreateSubject)
}

func (h *Handler) ListClasses(c *gin.Context) {
	var sessionID *uuid.UUID
	if raw := c.Query("session_id"); raw != "" {
		id, err := uuid.Parse(raw)
		if err != nil {
			httpx.Fail(c, httpx.Invalid("Invalid session_id", nil))
			return
		}
		sessionID = &id
	}

	out, err := h.svc.ListClasses(c.Request.Context(), httpx.Tx(c), httpx.MustActor(c), sessionID)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, out)
}

func (h *Handler) CreateClass(c *gin.Context) {
	var req CreateClassRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.Fail(c, httpx.Invalid("Invalid request body: "+err.Error(), nil))
		return
	}
	out, err := h.svc.CreateClass(c.Request.Context(), httpx.Tx(c), httpx.MustActor(c), req)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.Created(c, out)
}

func (h *Handler) ListSections(c *gin.Context) {
	classID, ok := pathUUID(c, "id")
	if !ok {
		return
	}
	out, err := h.svc.ListSections(c.Request.Context(), httpx.Tx(c), httpx.MustActor(c), classID)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, out)
}

func (h *Handler) CreateSection(c *gin.Context) {
	classID, ok := pathUUID(c, "id")
	if !ok {
		return
	}
	var req CreateSectionRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.Fail(c, httpx.Invalid("Invalid request body", nil))
		return
	}
	out, err := h.svc.CreateSection(c.Request.Context(), httpx.Tx(c), httpx.MustActor(c), classID, req)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.Created(c, out)
}

func (h *Handler) ListSubjects(c *gin.Context) {
	out, err := h.svc.ListSubjects(c.Request.Context(), httpx.Tx(c), httpx.MustActor(c))
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, out)
}

func (h *Handler) CreateSubject(c *gin.Context) {
	var req CreateSubjectRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.Fail(c, httpx.Invalid("Invalid request body", nil))
		return
	}
	out, err := h.svc.CreateSubject(c.Request.Context(), httpx.Tx(c), httpx.MustActor(c), req)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.Created(c, out)
}

func (h *Handler) AssignSubject(c *gin.Context) {
	classID, ok := pathUUID(c, "id")
	if !ok {
		return
	}
	var req AssignSubjectRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.Fail(c, httpx.Invalid("Invalid request body", nil))
		return
	}
	if err := h.svc.AssignSubject(c.Request.Context(), httpx.Tx(c), httpx.MustActor(c), classID, req); err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.NoContent(c)
}

func pathUUID(c *gin.Context, name string) (uuid.UUID, bool) {
	id, err := uuid.Parse(c.Param(name))
	if err != nil {
		httpx.Fail(c, httpx.Invalid("Invalid "+name, nil))
		return uuid.Nil, false
	}
	return id, true
}
