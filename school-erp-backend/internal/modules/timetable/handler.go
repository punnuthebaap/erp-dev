package timetable

import (
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/school-erp/backend/internal/httpx"
	"github.com/school-erp/backend/internal/middleware"
)

type Handler struct{ svc *Service }

func NewHandler(s *Service) *Handler { return &Handler{svc: s} }

func (h *Handler) Routes(g *gin.RouterGroup) {
	read := middleware.RequirePermission("timetable.read")
	manage := middleware.RequirePermission("timetable.manage")

	// The shape of the school day. Everything here is configuration a school
	// edits for itself — how many periods, how long, and which days it works.
	g.GET("/timetable/schedules", read, h.Schedules)
	g.POST("/timetable/schedules", manage, h.CreateSchedule)
	g.PUT("/timetable/schedules/:id/periods", manage, h.UpdatePeriods)
	g.DELETE("/timetable/schedules/:id", manage, h.DeleteSchedule)

	g.GET("/timetable/week", read, h.WorkingWeek)
	g.PUT("/timetable/week", manage, h.SetWorkingDay)

	// The timetable itself, read as a wall chart rather than a list of rows.
	g.GET("/timetable/sections/:id", read, h.SectionGrid)
	// No :id — "my timetable", resolved from the login. The screen a teacher
	// opens every morning should not require them to know their own staff id.
	g.GET("/timetable/me", read, h.MyGrid)
	g.GET("/timetable/teachers/:id", read, h.TeacherGrid)

	g.PUT("/timetable/slots", manage, h.SetSlot)
	g.DELETE("/timetable/slots/:id", manage, h.DeleteSlot)

	// Who is carrying how many periods. Refused to 'own' scope in the service —
	// it crosses every teacher in the branch.
	g.GET("/timetable/load", read, h.Load)
}

func (h *Handler) Schedules(c *gin.Context) {
	out, err := h.svc.Schedules(c.Request.Context(), httpx.Tx(c), httpx.MustActor(c),
		optionalUUID(c, "session_id"))
	respond(c, out, err)
}

func (h *Handler) CreateSchedule(c *gin.Context) {
	var req ScheduleRequest
	if !bind(c, &req) {
		return
	}
	out, err := h.svc.CreateSchedule(c.Request.Context(), httpx.Tx(c), httpx.MustActor(c), req)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.Created(c, out)
}

func (h *Handler) UpdatePeriods(c *gin.Context) {
	id, ok := pathUUID(c, "id")
	if !ok {
		return
	}
	var req struct {
		Periods []PeriodRequest `json:"periods"`
	}
	if !bind(c, &req) {
		return
	}
	out, err := h.svc.UpdatePeriods(c.Request.Context(), httpx.Tx(c), httpx.MustActor(c), id, req.Periods)
	respond(c, out, err)
}

func (h *Handler) DeleteSchedule(c *gin.Context) {
	id, ok := pathUUID(c, "id")
	if !ok {
		return
	}
	if err := h.svc.DeleteSchedule(c.Request.Context(), httpx.Tx(c), httpx.MustActor(c), id); err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.NoContent(c)
}

func (h *Handler) WorkingWeek(c *gin.Context) {
	out, err := h.svc.WorkingWeek(c.Request.Context(), httpx.Tx(c), httpx.MustActor(c),
		optionalUUID(c, "branch_id"), optionalUUID(c, "session_id"))
	respond(c, out, err)
}

func (h *Handler) SetWorkingDay(c *gin.Context) {
	var req WorkingDayRequest
	if !bind(c, &req) {
		return
	}
	out, err := h.svc.SetWorkingDay(c.Request.Context(), httpx.Tx(c), httpx.MustActor(c), req)
	respond(c, out, err)
}

func (h *Handler) SectionGrid(c *gin.Context) {
	id, ok := pathUUID(c, "id")
	if !ok {
		return
	}
	out, err := h.svc.SectionGrid(c.Request.Context(), httpx.Tx(c), httpx.MustActor(c), id)
	respond(c, out, err)
}

func (h *Handler) MyGrid(c *gin.Context) {
	out, err := h.svc.TeacherGrid(c.Request.Context(), httpx.Tx(c), httpx.MustActor(c), nil)
	respond(c, out, err)
}

func (h *Handler) TeacherGrid(c *gin.Context) {
	id, ok := pathUUID(c, "id")
	if !ok {
		return
	}
	out, err := h.svc.TeacherGrid(c.Request.Context(), httpx.Tx(c), httpx.MustActor(c), &id)
	respond(c, out, err)
}

func (h *Handler) SetSlot(c *gin.Context) {
	var req SlotRequest
	if !bind(c, &req) {
		return
	}
	out, err := h.svc.SetSlot(c.Request.Context(), httpx.Tx(c), httpx.MustActor(c), req)
	respond(c, out, err)
}

func (h *Handler) DeleteSlot(c *gin.Context) {
	id, ok := pathUUID(c, "id")
	if !ok {
		return
	}
	if err := h.svc.DeleteSlot(c.Request.Context(), httpx.Tx(c), httpx.MustActor(c), id); err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.NoContent(c)
}

func (h *Handler) Load(c *gin.Context) {
	out, err := h.svc.Load(c.Request.Context(), httpx.Tx(c), httpx.MustActor(c),
		optionalUUID(c, "branch_id"))
	respond(c, out, err)
}

// ─── helpers ─────────────────────────────────────────────────────────────────

func bind(c *gin.Context, v any) bool {
	if err := c.ShouldBindJSON(v); err != nil {
		httpx.Fail(c, httpx.Invalid("Invalid request body: "+err.Error(), nil))
		return false
	}
	return true
}

func respond(c *gin.Context, out any, err error) {
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, out)
}

func pathUUID(c *gin.Context, name string) (uuid.UUID, bool) {
	id, err := uuid.Parse(c.Param(name))
	if err != nil {
		httpx.Fail(c, httpx.ErrNotFound)
		return uuid.Nil, false
	}
	return id, true
}

func optionalUUID(c *gin.Context, name string) *uuid.UUID {
	raw := c.Query(name)
	if raw == "" {
		return nil
	}
	id, err := uuid.Parse(raw)
	if err != nil {
		return nil
	}
	return &id
}
