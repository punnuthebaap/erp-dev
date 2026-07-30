package staff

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
	read := middleware.RequirePermission("staff.read")
	manage := middleware.RequirePermission("staff.manage")

	g.GET("/staff", read, h.List)
	// Registered before /staff/:id so "teachers" is not parsed as an id.
	g.GET("/staff/teachers", read, h.Teachers)
	g.GET("/staff/:id", read, h.Get)
	g.POST("/staff", manage, h.Create)
	g.PATCH("/staff/:id", manage, h.Update)
}

func (h *Handler) List(c *gin.Context) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	perPage, _ := strconv.Atoi(c.DefaultQuery("per_page", "25"))

	out, total, err := h.svc.List(c.Request.Context(), httpx.Tx(c), httpx.MustActor(c), ListQuery{
		Search:  c.Query("search"),
		Status:  c.Query("status"),
		Page:    page,
		PerPage: perPage,
	})
	if err != nil {
		httpx.Fail(c, err)
		return
	}

	if page < 1 {
		page = 1
	}
	if perPage < 1 || perPage > 200 {
		perPage = 25
	}
	totalPages := int((total + int64(perPage) - 1) / int64(perPage))

	httpx.Paginated(c, out, httpx.Meta{
		Page: page, PerPage: perPage, Total: total, TotalPages: totalPages,
	})
}

func (h *Handler) Get(c *gin.Context) {
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		httpx.Fail(c, httpx.Invalid("Invalid staff id", nil))
		return
	}
	out, err := h.svc.Get(c.Request.Context(), httpx.Tx(c), httpx.MustActor(c), id)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, out)
}

func (h *Handler) Teachers(c *gin.Context) {
	out, err := h.svc.Teachers(c.Request.Context(), httpx.Tx(c), httpx.MustActor(c))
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
	actor := httpx.MustActor(c)
	out, err := h.svc.Create(c.Request.Context(), httpx.Tx(c), actor, req)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	c.Set(httpx.CtxAfterCommit, func() { h.svc.AfterWrite(c.Request.Context(), actor) })
	httpx.Created(c, out)
}

func (h *Handler) Update(c *gin.Context) {
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		httpx.Fail(c, httpx.Invalid("Invalid staff id", nil))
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
