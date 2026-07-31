package payments

import (
	"context"
	"io"
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/school-erp/backend/internal/httpx"
	"github.com/school-erp/backend/internal/middleware"
	"github.com/school-erp/backend/internal/platform/database"
)

// TenantLookup is the slice of the tenant resolver the webhook needs. An
// interface so this package does not depend on the resolver's whole surface.
type TenantLookup interface {
	ResolveBySlug(ctx context.Context, slug string) (database.Tenant, *pgxpool.Pool, error)
}

type Handler struct {
	svc     *Service
	tenants TenantLookup
	log     *slog.Logger
}

func NewHandler(s *Service, t TenantLookup, log *slog.Logger) *Handler {
	return &Handler{svc: s, tenants: t, log: log}
}

// Routes registers the authenticated half: configuring a gateway and starting a
// payment. The webhook is registered separately, on the public group.
func (h *Handler) Routes(g *gin.RouterGroup) {
	read := middleware.RequirePermission("fee.read")
	manage := middleware.RequirePermission("fee.manage")

	// What this build can verify. Read with fee.manage since it only matters when
	// configuring one.
	g.GET("/payments/providers", manage, h.Providers)
	g.GET("/payments/gateways", manage, h.Gateways)
	g.PUT("/payments/gateways", manage, h.SaveGateway)

	// The delivery log — the only place that can answer "the gateway says it
	// delivered and we have no payment".
	g.GET("/payments/webhook-events", manage, h.Events)

	// Starting a payment is gated on fee.read, not a new permission: a parent who
	// can see their child's fees can pay them, and 'own' scope confines them to
	// that child. A school that wants online payment off turns the gateway off,
	// which is one switch rather than a role edit per parent.
	g.POST("/payments/orders", read, h.CreateOrder)
	g.GET("/payments/students/:id/orders", read, h.Orders)
}

func (h *Handler) Providers(c *gin.Context) {
	httpx.OK(c, h.svc.Providers())
}

func (h *Handler) Gateways(c *gin.Context) {
	tenant := httpx.GetTenant(c)
	slug := ""
	if tenant != nil {
		slug = tenant.Slug
	}
	out, err := h.svc.Gateways(c.Request.Context(), httpx.Tx(c), httpx.MustActor(c), slug)
	respond(c, out, err)
}

func (h *Handler) SaveGateway(c *gin.Context) {
	var req GatewayRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.Fail(c, httpx.Invalid("Invalid request body: "+err.Error(), nil))
		return
	}
	tenant := httpx.GetTenant(c)
	slug := ""
	if tenant != nil {
		slug = tenant.Slug
	}
	out, err := h.svc.SaveGateway(c.Request.Context(), httpx.Tx(c), httpx.MustActor(c), slug, req)
	respond(c, out, err)
}

func (h *Handler) Events(c *gin.Context) {
	out, err := h.svc.Events(c.Request.Context(), httpx.Tx(c), 50, c.Query("problems") == "true")
	respond(c, out, err)
}

func (h *Handler) CreateOrder(c *gin.Context) {
	var req CreateOrderRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.Fail(c, httpx.Invalid("Invalid request body: "+err.Error(), nil))
		return
	}
	out, err := h.svc.CreateOrder(c.Request.Context(), httpx.Tx(c), httpx.MustActor(c), req)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.Created(c, out)
}

func (h *Handler) Orders(c *gin.Context) {
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		httpx.Fail(c, httpx.ErrNotFound)
		return
	}
	out, e := h.svc.Orders(c.Request.Context(), httpx.Tx(c), httpx.MustActor(c), id)
	respond(c, out, e)
}

func respond(c *gin.Context, out any, err error) {
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, out)
}

// ─── the webhook ─────────────────────────────────────────────────────────────

// maxWebhookBody caps what will be read into memory. A gateway payload is a few
// kilobytes; without a cap this is an unauthenticated endpoint anyone can use to
// make the process allocate.
const maxWebhookBody = 1 << 20 // 1 MiB

// PublicRoutes registers the gateway callback.
//
// This is the only route in the product that opens a tenant transaction without
// an authenticated user, so it does its own resolution rather than reusing the
// auth middleware — there is no token on a webhook to resolve anything from.
//
// The school is named in the URL because that is what a gateway dashboard is
// configured with. The slug is *not* treated as proof of anything: it selects
// which school's secrets to check, and the HMAC then decides. Naming another
// school's slug simply fails verification.
func (h *Handler) PublicRoutes(g *gin.RouterGroup) {
	g.POST("/webhooks/payments/:provider/:school", h.Webhook)
}

func (h *Handler) Webhook(c *gin.Context) {
	providerName := c.Param("provider")
	slug := c.Param("school")
	ctx := c.Request.Context()

	// The RAW body. Not a bound struct: the signature covers these exact bytes,
	// and any re-serialisation reorders JSON keys and invalidates it.
	body, err := io.ReadAll(io.LimitReader(c.Request.Body, maxWebhookBody))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"status": "unreadable"})
		return
	}

	tenant, pool, err := h.tenants.ResolveBySlug(ctx, slug)
	if err != nil {
		// Deliberately the same answer as a bad signature, and deliberately a 200:
		// a different status for a real-but-inactive school would let anyone
		// enumerate our customers by posting to guessed slugs.
		h.log.Warn("payment webhook for an unknown school",
			"provider", providerName, "school", slug, "error", err)
		c.JSON(http.StatusOK, gin.H{"status": "ignored"})
		return
	}

	// A transaction pinned to this school's schema, exactly like every other
	// write. The acting user is the gateway, which is not a user — recorded as the
	// nil uuid so the audit trail says "not a person" rather than blaming one.
	tx, err := database.BeginTenantTx(ctx, pool, tenant.SchemaName, uuid.Nil.String(), "school")
	if err != nil {
		h.log.Error("payment webhook could not open a transaction",
			"school", slug, "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"status": "error"})
		return
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback(ctx)
		}
	}()

	result, err := h.svc.HandleWebhook(ctx, tx, tenant.ID, providerName, body, c.Request.Header)
	if err != nil {
		// The one case worth a non-2xx: something genuinely failed and retrying
		// might work. The rollback discards the event row too, so the retry is not
		// mistaken for a duplicate.
		h.log.Error("payment webhook failed",
			"school", slug, "provider", providerName, "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"status": "retry"})
		return
	}

	if err := tx.Commit(ctx); err != nil {
		h.log.Error("payment webhook could not commit", "school", slug, "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"status": "retry"})
		return
	}
	committed = true

	h.log.Info("payment webhook",
		"school", slug, "provider", providerName,
		"status", result.Status, "event_id", result.EventID, "receipt", result.ReceiptNo)

	// 200 for everything the gateway should stop retrying — including a refusal.
	// A rejected delivery is our problem to look at, not something the gateway can
	// fix by sending it again.
	c.JSON(http.StatusOK, result)
}
