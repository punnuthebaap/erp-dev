package student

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
	read := middleware.RequirePermission("student.read")
	manage := middleware.RequirePermission("student.manage")

	g.GET("/students", read, h.List)
	g.GET("/students/:id", read, h.Get)
	g.POST("/students", manage, h.Admit)
	g.PATCH("/students/:id", manage, h.Update)
	g.POST("/students/:id/transfer", manage, h.Transfer)

	g.GET("/students/:id/guardians", middleware.RequirePermission("guardian.read"), h.ListGuardians)
	g.POST("/students/:id/guardians", middleware.RequirePermission("guardian.manage"), h.AddGuardian)
}

func (h *Handler) List(c *gin.Context) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	perPage, _ := strconv.Atoi(c.DefaultQuery("per_page", "25"))

	q := ListQuery{
		Search:  c.Query("search"),
		Status:  c.Query("status"),
		Page:    page,
		PerPage: perPage,
	}
	for _, f := range []struct {
		name string
		dst  **uuid.UUID
	}{
		{"class_id", &q.ClassID}, {"section_id", &q.SectionID}, {"session_id", &q.SessionID},
	} {
		if raw := c.Query(f.name); raw != "" {
			id, err := uuid.Parse(raw)
			if err != nil {
				httpx.Fail(c, httpx.Invalid("Invalid "+f.name, nil))
				return
			}
			*f.dst = &id
		}
	}

	out, total, err := h.svc.List(c.Request.Context(), httpx.Tx(c), httpx.MustActor(c), q)
	if err != nil {
		httpx.Fail(c, err)
		return
	}

	if q.Page < 1 {
		q.Page = 1
	}
	if q.PerPage < 1 || q.PerPage > 200 {
		q.PerPage = 25
	}
	httpx.Paginated(c, out, httpx.Meta{
		Page:       q.Page,
		PerPage:    q.PerPage,
		Total:      total,
		TotalPages: int((total + int64(q.PerPage) - 1) / int64(q.PerPage)),
	})
}

func (h *Handler) Get(c *gin.Context) {
	id, ok := pathUUID(c, "id")
	if !ok {
		return
	}
	out, err := h.svc.Get(c.Request.Context(), httpx.Tx(c), httpx.MustActor(c), id)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, out)
}

func (h *Handler) Admit(c *gin.Context) {
	var req AdmitRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.Fail(c, httpx.Invalid("Invalid request body: "+err.Error(), nil))
		return
	}
	actor := httpx.MustActor(c)
	out, err := h.svc.Admit(c.Request.Context(), httpx.Tx(c), actor, req)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	// The provisioning job must not start until the queue rows are committed, or
	// it claims nothing and the login waits for the next tick.
	c.Set(httpx.CtxAfterCommit, func() { h.svc.AfterWrite(c.Request.Context(), actor) })
	httpx.Created(c, out)
}

func (h *Handler) Update(c *gin.Context) {
	id, ok := pathUUID(c, "id")
	if !ok {
		return
	}
	var req UpdateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.Fail(c, httpx.Invalid("Invalid request body", nil))
		return
	}
	out, err := h.svc.Update(c.Request.Context(), httpx.Tx(c), httpx.MustActor(c), id, req)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, out)
}

func (h *Handler) Transfer(c *gin.Context) {
	id, ok := pathUUID(c, "id")
	if !ok {
		return
	}
	var req TransferRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.Fail(c, httpx.Invalid("Invalid request body", nil))
		return
	}
	out, err := h.svc.Transfer(c.Request.Context(), httpx.Tx(c), httpx.MustActor(c), id, req)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, out)
}

func (h *Handler) ListGuardians(c *gin.Context) {
	id, ok := pathUUID(c, "id")
	if !ok {
		return
	}
	out, err := h.svc.ListGuardians(c.Request.Context(), httpx.Tx(c), httpx.MustActor(c), id)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, out)
}

func (h *Handler) AddGuardian(c *gin.Context) {
	id, ok := pathUUID(c, "id")
	if !ok {
		return
	}
	var req GuardianRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.Fail(c, httpx.Invalid("Invalid request body", nil))
		return
	}
	actor := httpx.MustActor(c)
	out, err := h.svc.AddGuardian(c.Request.Context(), httpx.Tx(c), actor, id, req)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	c.Set(httpx.CtxAfterCommit, func() { h.svc.AfterWrite(c.Request.Context(), actor) })
	httpx.Created(c, out)
}

func pathUUID(c *gin.Context, name string) (uuid.UUID, bool) {
	id, err := uuid.Parse(c.Param(name))
	if err != nil {
		httpx.Fail(c, httpx.Invalid("Invalid "+name, nil))
		return uuid.Nil, false
	}
	return id, true
}
