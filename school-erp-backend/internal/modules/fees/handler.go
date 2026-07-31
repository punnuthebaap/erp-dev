package fees

import (
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/school-erp/backend/internal/httpx"
	"github.com/school-erp/backend/internal/middleware"
)

type Handler struct{ svc *Service }

func NewHandler(s *Service) *Handler { return &Handler{svc: s} }

func (h *Handler) Routes(g *gin.RouterGroup) {
	read := middleware.RequirePermission("fee.read")
	manage := middleware.RequirePermission("fee.manage")
	waive := middleware.RequirePermission("fee.waive")

	// Configuration. Everything a school shapes for itself lives behind
	// fee.manage: heads, terms and structures are all editable data.
	g.GET("/fees/heads", read, h.ListHeads)
	g.POST("/fees/heads", manage, h.CreateHead)

	g.GET("/fees/terms", read, h.ListTerms)
	g.POST("/fees/terms", manage, h.CreateTerm)

	// Configuration the UI renders from rather than hard-coding. Payment modes
	// and fee policy are read with fee.read so the collection screen can build
	// its own form from whatever the school has set up.
	g.GET("/fees/payment-modes", read, h.ListPaymentModes)
	g.POST("/fees/payment-modes", manage, h.CreatePaymentMode)
	g.PATCH("/fees/payment-modes/:id", manage, h.SetPaymentModeActive)

	g.GET("/fees/settings", read, h.Settings)
	g.PATCH("/fees/settings", manage, h.UpdateSettings)

	g.GET("/fees/structures", read, h.ListStructures)
	g.POST("/fees/structures", manage, h.CreateStructure)
	g.GET("/fees/structures/:id", read, h.GetStructure)
	g.PUT("/fees/structures/:id/items", manage, h.UpdateItems)
	g.POST("/fees/structures/:id/publish", manage, h.PublishStructure)
	// Clone into another branch of the same school, another session, or both.
	g.POST("/fees/structures/:id/copy", manage, h.CopyStructure)

	// Assignment.
	g.POST("/fees/assign", manage, h.Assign)
	g.POST("/fees/assign/section", manage, h.BulkAssign)

	// Per student. These are the routes a parent hits, so they are gated by
	// fee.read and narrowed to 'own' inside the service.
	g.GET("/fees/students/:id", read, h.Assignment)
	g.GET("/fees/students/:id/demand", read, h.Demand)

	// Waiving is its own permission: it is giving away the school's money.
	g.POST("/fees/students/:id/concessions", waive, h.AddConcession)
	g.DELETE("/fees/students/:id/concessions/:cid", waive, h.RemoveConcession)

	// ─── stage 4: invoicing and collection ───────────────────────────────────
	//
	// Raising a bill is fee.manage — it is a decision about what a school
	// charges. Taking money is fee.collect, which the accountant and the front
	// desk hold and which deliberately does NOT include manage: the person at the
	// counter should not be able to change what is owed.
	collect := middleware.RequirePermission("fee.collect")

	g.POST("/fees/invoices/generate", manage, h.GenerateInvoices)
	g.GET("/fees/invoices/:id", read, h.Invoice)
	g.POST("/fees/invoices/:id/cancel", manage, h.CancelInvoice)

	g.POST("/fees/collect", collect, h.Collect)
	g.GET("/fees/receipts/:id", read, h.Receipt)
	// Voiding a receipt reverses money that has already been taken, so it sits
	// with collection rather than with reads.
	g.POST("/fees/receipts/:id/cancel", collect, h.CancelPayment)

	// The three screens the money side is actually used through.
	g.GET("/fees/students/:id/account", read, h.Account)
	g.GET("/fees/students/:id/passbook", read, h.Passbook)
	g.GET("/fees/dues", read, h.Dues)
	g.GET("/fees/daybook", read, h.DayBook)
}

func (h *Handler) ListHeads(c *gin.Context) {
	out, err := h.svc.ListHeads(c.Request.Context(), httpx.Tx(c), c.Query("all") != "true")
	respond(c, out, err)
}

func (h *Handler) CreateHead(c *gin.Context) {
	var req HeadRequest
	if !bind(c, &req) {
		return
	}
	out, err := h.svc.CreateHead(c.Request.Context(), httpx.Tx(c), req)
	created(c, out, err)
}

func (h *Handler) ListTerms(c *gin.Context) {
	out, err := h.svc.ListTerms(c.Request.Context(), httpx.Tx(c), optionalUUID(c, "session_id"))
	respond(c, out, err)
}

func (h *Handler) CreateTerm(c *gin.Context) {
	var req TermRequest
	if !bind(c, &req) {
		return
	}
	out, err := h.svc.CreateTerm(c.Request.Context(), httpx.Tx(c), req)
	created(c, out, err)
}

func (h *Handler) ListStructures(c *gin.Context) {
	out, err := h.svc.ListStructures(c.Request.Context(), httpx.Tx(c), httpx.MustActor(c),
		optionalUUID(c, "session_id"), optionalUUID(c, "class_id"))
	respond(c, out, err)
}

func (h *Handler) GetStructure(c *gin.Context) {
	id, ok := pathUUID(c, "id")
	if !ok {
		return
	}
	out, err := h.svc.GetStructure(c.Request.Context(), httpx.Tx(c), httpx.MustActor(c), id)
	respond(c, out, err)
}

func (h *Handler) CreateStructure(c *gin.Context) {
	var req StructureRequest
	if !bind(c, &req) {
		return
	}
	out, err := h.svc.CreateStructure(c.Request.Context(), httpx.Tx(c), httpx.MustActor(c), req)
	created(c, out, err)
}

func (h *Handler) UpdateItems(c *gin.Context) {
	id, ok := pathUUID(c, "id")
	if !ok {
		return
	}
	var req struct {
		Items []ItemRequest `json:"items"`
	}
	if !bind(c, &req) {
		return
	}
	out, err := h.svc.UpdateItems(c.Request.Context(), httpx.Tx(c), httpx.MustActor(c), id, req.Items)
	respond(c, out, err)
}

func (h *Handler) PublishStructure(c *gin.Context) {
	id, ok := pathUUID(c, "id")
	if !ok {
		return
	}
	out, err := h.svc.PublishStructure(c.Request.Context(), httpx.Tx(c), httpx.MustActor(c), id)
	respond(c, out, err)
}

func (h *Handler) CopyStructure(c *gin.Context) {
	id, ok := pathUUID(c, "id")
	if !ok {
		return
	}
	var req CopyStructureRequest
	if !bind(c, &req) {
		return
	}
	out, err := h.svc.CopyStructure(c.Request.Context(), httpx.Tx(c), httpx.MustActor(c), id, req)
	created(c, out, err)
}

func (h *Handler) Assign(c *gin.Context) {
	var req AssignRequest
	if !bind(c, &req) {
		return
	}
	out, err := h.svc.Assign(c.Request.Context(), httpx.Tx(c), httpx.MustActor(c), req)
	created(c, out, err)
}

func (h *Handler) BulkAssign(c *gin.Context) {
	var req BulkAssignRequest
	if !bind(c, &req) {
		return
	}
	out, err := h.svc.BulkAssign(c.Request.Context(), httpx.Tx(c), httpx.MustActor(c), req)
	respond(c, out, err)
}

func (h *Handler) Assignment(c *gin.Context) {
	id, ok := pathUUID(c, "id")
	if !ok {
		return
	}
	out, err := h.svc.Assignment(c.Request.Context(), httpx.Tx(c), httpx.MustActor(c), id)
	respond(c, out, err)
}

func (h *Handler) Demand(c *gin.Context) {
	id, ok := pathUUID(c, "id")
	if !ok {
		return
	}
	out, err := h.svc.Demand(c.Request.Context(), httpx.Tx(c), httpx.MustActor(c), id)
	respond(c, out, err)
}

func (h *Handler) AddConcession(c *gin.Context) {
	id, ok := pathUUID(c, "id")
	if !ok {
		return
	}
	var req ConcessionRequest
	if !bind(c, &req) {
		return
	}
	out, err := h.svc.AddConcession(c.Request.Context(), httpx.Tx(c), httpx.MustActor(c), id, req)
	created(c, out, err)
}

func (h *Handler) RemoveConcession(c *gin.Context) {
	id, ok := pathUUID(c, "id")
	if !ok {
		return
	}
	cid, ok := pathUUID(c, "cid")
	if !ok {
		return
	}
	if err := h.svc.RemoveConcession(c.Request.Context(), httpx.Tx(c), httpx.MustActor(c), id, cid); err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.NoContent(c)
}

// ─── small shared helpers ────────────────────────────────────────────────────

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

func created(c *gin.Context, out any, err error) {
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.Created(c, out)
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

// ─── configuration handlers ──────────────────────────────────────────────────

func (h *Handler) ListPaymentModes(c *gin.Context) {
	out, err := h.svc.PaymentModes(c.Request.Context(), httpx.Tx(c), httpx.MustActor(c),
		c.Query("all") == "true")
	respond(c, out, err)
}

func (h *Handler) CreatePaymentMode(c *gin.Context) {
	var req PaymentModeRequest
	if !bind(c, &req) {
		return
	}
	out, err := h.svc.CreatePaymentMode(c.Request.Context(), httpx.Tx(c), httpx.MustActor(c), req)
	created(c, out, err)
}

func (h *Handler) SetPaymentModeActive(c *gin.Context) {
	id, ok := pathUUID(c, "id")
	if !ok {
		return
	}
	var req struct {
		IsActive bool `json:"is_active"`
	}
	if !bind(c, &req) {
		return
	}
	if err := h.svc.SetPaymentModeActive(c.Request.Context(), httpx.Tx(c), id, req.IsActive); err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.NoContent(c)
}

func (h *Handler) Settings(c *gin.Context) {
	out, err := h.svc.Settings(c.Request.Context(), httpx.Tx(c), httpx.MustActor(c),
		optionalUUID(c, "branch_id"))
	respond(c, out, err)
}

func (h *Handler) UpdateSettings(c *gin.Context) {
	var req SettingsRequest
	if !bind(c, &req) {
		return
	}
	out, err := h.svc.UpdateSettings(c.Request.Context(), httpx.Tx(c), httpx.MustActor(c), req)
	respond(c, out, err)
}
