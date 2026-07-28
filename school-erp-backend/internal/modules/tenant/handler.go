package tenant

import (
	"github.com/gin-gonic/gin"

	"github.com/school-erp/backend/internal/httpx"
	"github.com/school-erp/backend/internal/middleware"
)

type Handler struct{ svc *Service }

func NewHandler(s *Service) *Handler { return &Handler{svc: s} }

// Routes:
//
//	platform — our own console, no tenant context (school provisioning)
//	tenantScoped — school users, behind ResolveTenant + TenantTx
func (h *Handler) Routes(platform, tenantScoped *gin.RouterGroup) {
	platform.POST("/schools", h.Provision)
	platform.GET("/schools", h.ListSchools)

	tenantScoped.GET("/branches", middleware.RequirePermission("tenant.read"), h.ListBranches)
	tenantScoped.POST("/branches", middleware.RequirePermission("tenant.manage"), h.CreateBranch)
	tenantScoped.GET("/roles", middleware.RequirePermission("role.read"), h.ListRoles)
}

func (h *Handler) Provision(c *gin.Context) {
	var req ProvisionRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.Fail(c, httpx.Invalid("Invalid request body: "+err.Error(), nil))
		return
	}
	resp, err := h.svc.Provision(c.Request.Context(), req)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.Created(c, resp)
}

func (h *Handler) ListSchools(c *gin.Context) {
	schools, err := h.svc.ListSchools(c.Request.Context())
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, schools)
}

func (h *Handler) ListBranches(c *gin.Context) {
	branches, err := h.svc.ListBranches(c)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, branches)
}

func (h *Handler) CreateBranch(c *gin.Context) {
	var req CreateBranchRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.Fail(c, httpx.Invalid("Invalid request body", nil))
		return
	}
	b, err := h.svc.CreateBranch(c, req)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.Created(c, b)
}

func (h *Handler) ListRoles(c *gin.Context) {
	roles, err := h.svc.ListRoles(c)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, roles)
}
