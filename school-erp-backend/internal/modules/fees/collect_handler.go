package fees

import (
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/school-erp/backend/internal/httpx"
)

// HTTP for invoicing and collection. Thin by design: binding, scope-free
// argument shuffling, and nothing else. Every rule lives in the service, and the
// arithmetic it depends on lives in collect.go where it can be tested without a
// server.

func (h *Handler) GenerateInvoices(c *gin.Context) {
	var req GenerateInvoicesRequest
	if !bind(c, &req) {
		return
	}
	out, err := h.svc.GenerateInvoices(c.Request.Context(), httpx.Tx(c), httpx.MustActor(c), req)
	respond(c, out, err)
}

func (h *Handler) Invoice(c *gin.Context) {
	id, ok := pathUUID(c, "id")
	if !ok {
		return
	}
	out, err := h.svc.Invoice(c.Request.Context(), httpx.Tx(c), httpx.MustActor(c), id)
	respond(c, out, err)
}

func (h *Handler) CancelInvoice(c *gin.Context) {
	id, ok := pathUUID(c, "id")
	if !ok {
		return
	}
	var req CancelRequest
	if !bind(c, &req) {
		return
	}
	out, err := h.svc.CancelInvoice(c.Request.Context(), httpx.Tx(c), httpx.MustActor(c), id, req.Reason)
	respond(c, out, err)
}

func (h *Handler) Collect(c *gin.Context) {
	var req CollectRequest
	if !bind(c, &req) {
		return
	}
	out, err := h.svc.Collect(c.Request.Context(), httpx.Tx(c), httpx.MustActor(c), req)
	created(c, out, err)
}

func (h *Handler) Receipt(c *gin.Context) {
	id, ok := pathUUID(c, "id")
	if !ok {
		return
	}
	out, err := h.svc.Receipt(c.Request.Context(), httpx.Tx(c), httpx.MustActor(c), id)
	respond(c, out, err)
}

func (h *Handler) CancelPayment(c *gin.Context) {
	id, ok := pathUUID(c, "id")
	if !ok {
		return
	}
	var req CancelRequest
	if !bind(c, &req) {
		return
	}
	out, err := h.svc.CancelPayment(c.Request.Context(), httpx.Tx(c), httpx.MustActor(c), id, req.Reason)
	respond(c, out, err)
}

func (h *Handler) Account(c *gin.Context) {
	id, ok := pathUUID(c, "id")
	if !ok {
		return
	}
	out, err := h.svc.Account(c.Request.Context(), httpx.Tx(c), httpx.MustActor(c), id)
	respond(c, out, err)
}

func (h *Handler) Passbook(c *gin.Context) {
	id, ok := pathUUID(c, "id")
	if !ok {
		return
	}
	out, err := h.svc.Passbook(c.Request.Context(), httpx.Tx(c), httpx.MustActor(c), id)
	respond(c, out, err)
}

func (h *Handler) Dues(c *gin.Context) {
	f := DuesFilter{
		SessionID:   optionalUUID(c, "session_id"),
		BranchID:    optionalUUID(c, "branch_id"),
		ClassID:     optionalUUID(c, "class_id"),
		SectionID:   optionalUUID(c, "section_id"),
		TermID:      optionalUUID(c, "term_id"),
		OverdueOnly: c.Query("overdue") == "true",
		Limit:       atoiOr(c.Query("limit"), 100),
		Offset:      atoiOr(c.Query("offset"), 0),
	}
	out, err := h.svc.Dues(c.Request.Context(), httpx.Tx(c), httpx.MustActor(c), f)
	respond(c, out, err)
}

func (h *Handler) DayBook(c *gin.Context) {
	out, err := h.svc.DayBook(c.Request.Context(), httpx.Tx(c), httpx.MustActor(c),
		optionalUUID(c, "branch_id"), c.Query("date"))
	respond(c, out, err)
}

func atoiOr(raw string, fallback int) int {
	if raw == "" {
		return fallback
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 0 {
		return fallback
	}
	return n
}
