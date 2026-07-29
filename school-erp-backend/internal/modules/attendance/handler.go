package attendance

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
	read := middleware.RequirePermission("attendance.read")
	mark := middleware.RequirePermission("attendance.mark")
	staffRead := middleware.RequirePermission("staff_attendance.read")
	staffMark := middleware.RequirePermission("staff_attendance.mark")
	calRead := middleware.RequirePermission("calendar.read")
	calManage := middleware.RequirePermission("calendar.manage")

	// Static segments are registered before /:id-style routes so "staff" and
	// "summary" are never parsed as an identifier.
	g.GET("/attendance/roster", read, h.Roster)
	g.POST("/attendance/mark", mark, h.Mark)
	// Reachable two ways: a class teacher through attendance.read (their own
	// sections) and the accounts office through attendance.report (every section,
	// without marking rights). The service applies whichever is wider.
	g.GET("/attendance/summary",
		middleware.RequireAnyPermission("attendance.read", "attendance.report"), h.Summary)
	g.GET("/attendance/staff", staffRead, h.StaffRoster)
	g.POST("/attendance/staff/mark", staffMark, h.MarkStaff)
	g.GET("/attendance/student/:id", read, h.Student)

	g.GET("/calendar/settings", calRead, h.Settings)
	g.GET("/calendar/holidays", calRead, h.Holidays)
	g.POST("/calendar/holidays", calManage, h.CreateHoliday)
	g.DELETE("/calendar/holidays/:id", calManage, h.DeleteHoliday)
}

func (h *Handler) Roster(c *gin.Context) {
	sectionID, err := uuid.Parse(c.Query("section_id"))
	if err != nil {
		httpx.Fail(c, httpx.Invalid("section_id is required", map[string]string{"section_id": "required"}))
		return
	}
	period, _ := strconv.Atoi(c.DefaultQuery("period", "0"))

	out, err := h.svc.Roster(c.Request.Context(), httpx.Tx(c), httpx.MustActor(c),
		sectionID, c.Query("date"), int16(period))
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, out)
}

func (h *Handler) Mark(c *gin.Context) {
	var req MarkRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.Fail(c, httpx.Invalid("Invalid request body: "+err.Error(), nil))
		return
	}
	out, err := h.svc.Mark(c.Request.Context(), httpx.Tx(c), httpx.MustActor(c), req)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, out)
}

func (h *Handler) Summary(c *gin.Context) {
	sectionID, err := uuid.Parse(c.Query("section_id"))
	if err != nil {
		httpx.Fail(c, httpx.Invalid("section_id is required", map[string]string{"section_id": "required"}))
		return
	}
	out, err := h.svc.SectionSummary(c.Request.Context(), httpx.Tx(c), httpx.MustActor(c),
		sectionID, c.Query("from"), c.Query("to"))
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, out)
}

func (h *Handler) Student(c *gin.Context) {
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		httpx.Fail(c, httpx.Invalid("Invalid student id", nil))
		return
	}
	out, err := h.svc.Student(c.Request.Context(), httpx.Tx(c), httpx.MustActor(c),
		id, c.Query("from"), c.Query("to"))
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, out)
}

func (h *Handler) StaffRoster(c *gin.Context) {
	out, err := h.svc.StaffRoster(c.Request.Context(), httpx.Tx(c), httpx.MustActor(c), c.Query("date"))
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, out)
}

func (h *Handler) MarkStaff(c *gin.Context) {
	var req StaffMarkRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.Fail(c, httpx.Invalid("Invalid request body: "+err.Error(), nil))
		return
	}
	out, err := h.svc.MarkStaff(c.Request.Context(), httpx.Tx(c), httpx.MustActor(c), req)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, out)
}

func (h *Handler) Settings(c *gin.Context) {
	out, err := h.svc.Settings(c.Request.Context(), httpx.Tx(c), httpx.MustActor(c))
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, out)
}

func (h *Handler) Holidays(c *gin.Context) {
	out, err := h.svc.Holidays(c.Request.Context(), httpx.Tx(c), httpx.MustActor(c))
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, out)
}

func (h *Handler) CreateHoliday(c *gin.Context) {
	var req HolidayRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.Fail(c, httpx.Invalid("Invalid request body: "+err.Error(), nil))
		return
	}
	out, err := h.svc.CreateHoliday(c.Request.Context(), httpx.Tx(c), httpx.MustActor(c), req)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.Created(c, out)
}

func (h *Handler) DeleteHoliday(c *gin.Context) {
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		httpx.Fail(c, httpx.Invalid("Invalid holiday id", nil))
		return
	}
	if err := h.svc.DeleteHoliday(c.Request.Context(), httpx.Tx(c), httpx.MustActor(c), id); err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.NoContent(c)
}
