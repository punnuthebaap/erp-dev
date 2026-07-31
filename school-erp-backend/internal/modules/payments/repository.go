package payments

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/school-erp/backend/internal/modules/ledger"
)

var ErrNotFound = errors.New("not found")

type Repository struct{}

func NewRepository() *Repository { return &Repository{} }

func parse(s string) (ledger.Money, error) { return ledger.ParseMoney(s) }

// ─── gateways ────────────────────────────────────────────────────────────────

// gatewayCols deliberately excludes key_secret and webhook_secret. Only
// ActiveSecrets below reads those, and only the webhook verifier calls it.
const gatewayCols = `
	id, provider, display_name, branch_id, key_id,
	key_secret <> '' AS has_secret, webhook_secret <> '' AS has_webhook_secret,
	payment_mode_id, is_test, is_active, updated_at`

func (r *Repository) ListGateways(ctx context.Context, tx pgx.Tx, branchFilter *uuid.UUID) ([]Gateway, error) {
	rows, err := tx.Query(ctx, `
		SELECT `+gatewayCols+`
		  FROM payment_gateways
		 WHERE (branch_id IS NULL OR $1::uuid IS NULL OR branch_id = $1)
		 ORDER BY provider, branch_id NULLS FIRST`, branchFilter)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Gateway
	for rows.Next() {
		var g Gateway
		if err := rows.Scan(&g.ID, &g.Provider, &g.DisplayName, &g.BranchID, &g.KeyID,
			&g.HasSecret, &g.HasWebhookSecret, &g.PaymentModeID,
			&g.IsTest, &g.IsActive, &g.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// ActiveGateway is the one a new order should use: the branch's own if it has
// one, otherwise the school-wide fallback. The same shape as every other piece
// of configuration here.
func (r *Repository) ActiveGateway(ctx context.Context, tx pgx.Tx, branchID uuid.UUID) (*Gateway, error) {
	var g Gateway
	err := tx.QueryRow(ctx, `
		SELECT `+gatewayCols+`
		  FROM payment_gateways
		 WHERE is_active AND (branch_id = $1 OR branch_id IS NULL)
		 ORDER BY branch_id NULLS LAST
		 LIMIT 1`, branchID,
	).Scan(&g.ID, &g.Provider, &g.DisplayName, &g.BranchID, &g.KeyID,
		&g.HasSecret, &g.HasWebhookSecret, &g.PaymentModeID,
		&g.IsTest, &g.IsActive, &g.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &g, err
}

// GatewaySecret is one candidate for verifying a delivery.
type GatewaySecret struct {
	ID            uuid.UUID
	BranchID      *uuid.UUID
	WebhookSecret string
	PaymentModeID *uuid.UUID
	IsTest        bool
}

// ActiveSecrets returns every active gateway for a provider in this school.
//
// Plural because a webhook cannot say which branch it belongs to until it has
// been parsed, and it must not be parsed until it has been verified. So the
// handler tries each candidate's secret. In practice there is one; a chain with
// per-campus merchant accounts has a handful, and trying a handful of HMACs is
// nothing next to a database round trip.
func (r *Repository) ActiveSecrets(ctx context.Context, tx pgx.Tx, provider string) ([]GatewaySecret, error) {
	rows, err := tx.Query(ctx, `
		SELECT id, branch_id, webhook_secret, payment_mode_id, is_test
		  FROM payment_gateways
		 WHERE provider = $1 AND is_active
		 ORDER BY branch_id NULLS LAST`, provider)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []GatewaySecret
	for rows.Next() {
		var s GatewaySecret
		if err := rows.Scan(&s.ID, &s.BranchID, &s.WebhookSecret, &s.PaymentModeID, &s.IsTest); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// SaveGateway upserts on (provider, branch_id). COALESCE on nullable parameters
// means an omitted field is left alone rather than blanked, so a settings form
// can send one switch without resending the secrets it was never shown.
func (r *Repository) SaveGateway(ctx context.Context, tx pgx.Tx, req GatewayRequest) (uuid.UUID, error) {
	var id uuid.UUID
	err := tx.QueryRow(ctx, `
		INSERT INTO payment_gateways
		    (provider, display_name, branch_id, key_id, key_secret, webhook_secret,
		     payment_mode_id, is_test, is_active)
		VALUES ($1, COALESCE($2,''), $3, COALESCE($4,''), COALESCE($5,''), COALESCE($6,''),
		        $7, COALESCE($8,true), COALESCE($9,false))
		ON CONFLICT (provider, branch_id) DO UPDATE SET
		    display_name    = COALESCE($2, payment_gateways.display_name),
		    key_id          = COALESCE($4, payment_gateways.key_id),
		    key_secret      = COALESCE($5, payment_gateways.key_secret),
		    webhook_secret  = COALESCE($6, payment_gateways.webhook_secret),
		    payment_mode_id = COALESCE($7, payment_gateways.payment_mode_id),
		    is_test         = COALESCE($8, payment_gateways.is_test),
		    is_active       = COALESCE($9, payment_gateways.is_active),
		    updated_at      = now()
		RETURNING id`,
		req.Provider, req.DisplayName, req.BranchID, req.KeyID, req.KeySecret,
		req.WebhookSecret, req.PaymentModeID, req.IsTest, req.IsActive,
	).Scan(&id)
	return id, err
}

func (r *Repository) GetGateway(ctx context.Context, tx pgx.Tx, id uuid.UUID) (*Gateway, error) {
	var g Gateway
	err := tx.QueryRow(ctx, `SELECT `+gatewayCols+` FROM payment_gateways WHERE id = $1`, id).Scan(&g.ID, &g.Provider, &g.DisplayName, &g.BranchID, &g.KeyID,
		&g.HasSecret, &g.HasWebhookSecret, &g.PaymentModeID,
		&g.IsTest, &g.IsActive, &g.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &g, err
}

// ─── orders ──────────────────────────────────────────────────────────────────

const orderCols = `
	o.id, o.branch_id, o.student_id, o.session_id, o.gateway_id, o.provider,
	COALESCE(o.provider_order_id, ''), o.amount::text, o.allocations::text,
	o.status, COALESCE(o.failure_reason, ''), o.payment_id,
	COALESCE(p.receipt_no, ''), o.created_at, o.paid_at`

const orderFrom = `
	  FROM payment_orders o
	  LEFT JOIN fee_payments p ON p.id = o.payment_id`

func scanOrder(row pgx.Row) (*Order, error) {
	var (
		o                   Order
		amount, allocations string
	)
	err := row.Scan(&o.ID, &o.BranchID, &o.StudentID, &o.SessionID, &o.GatewayID, &o.Provider,
		&o.ProviderOrderID, &amount, &allocations, &o.Status, &o.FailureReason,
		&o.PaymentID, &o.ReceiptNo, &o.CreatedAt, &o.PaidAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if o.Amount, err = parse(amount); err != nil {
		return nil, err
	}
	if allocations != "" && allocations != "[]" {
		if err := json.Unmarshal([]byte(allocations), &o.Allocations); err != nil {
			return nil, err
		}
	}
	return &o, nil
}

func (r *Repository) CreateOrder(ctx context.Context, tx pgx.Tx, o Order, by *uuid.UUID) (uuid.UUID, error) {
	allocations, err := json.Marshal(o.Allocations)
	if err != nil {
		return uuid.Nil, err
	}
	if o.Allocations == nil {
		allocations = []byte("[]")
	}

	var id uuid.UUID
	err = tx.QueryRow(ctx, `
		INSERT INTO payment_orders
		    (branch_id, student_id, session_id, gateway_id, provider, amount, allocations, created_by)
		VALUES ($1, $2, $3, $4, $5, $6::numeric, $7::jsonb, $8)
		RETURNING id`,
		o.BranchID, o.StudentID, o.SessionID, o.GatewayID, o.Provider,
		o.Amount.String(), string(allocations), by).Scan(&id)
	return id, err
}

func (r *Repository) GetOrder(ctx context.Context, tx pgx.Tx, id uuid.UUID) (*Order, error) {
	return scanOrder(tx.QueryRow(ctx, `SELECT `+orderCols+orderFrom+` WHERE o.id = $1`, id))
}

// OrderByProviderID matches a delivery when the gateway did not echo our own
// reference back — an order created from a dashboard, for instance.
func (r *Repository) OrderByProviderID(ctx context.Context, tx pgx.Tx, provider, providerOrderID string) (*Order, error) {
	if providerOrderID == "" {
		return nil, ErrNotFound
	}
	return scanOrder(tx.QueryRow(ctx, `
		SELECT `+orderCols+orderFrom+`
		 WHERE o.provider = $1 AND o.provider_order_id = $2`, provider, providerOrderID))
}

// OrderCreatedBy is the user who started the payment — for an online payment,
// the parent. Used as the acting user when the webhook settles it, because "the
// parent paid this themselves" is literally what happened.
func (r *Repository) OrderCreatedBy(ctx context.Context, tx pgx.Tx, id uuid.UUID) (*uuid.UUID, error) {
	var by *uuid.UUID
	err := tx.QueryRow(ctx, `SELECT created_by FROM payment_orders WHERE id = $1`, id).Scan(&by)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	return by, err
}

func (r *Repository) SetProviderOrderID(ctx context.Context, tx pgx.Tx, id uuid.UUID, providerOrderID string) error {
	_, err := tx.Exec(ctx, `
		UPDATE payment_orders SET provider_order_id = NULLIF($2,''), updated_at = now()
		 WHERE id = $1`, id, providerOrderID)
	return err
}

// MarkOrderPaid closes an order against the receipt that settled it.
//
// The WHERE narrows to status='created' so a second delivery cannot re-close an
// order that is already paid. Combined with the unique event id, that is belt
// and braces — and both are cheap next to crediting a payment twice.
func (r *Repository) MarkOrderPaid(ctx context.Context, tx pgx.Tx, id, paymentID uuid.UUID) error {
	tag, err := tx.Exec(ctx, `
		UPDATE payment_orders
		   SET status = 'paid', payment_id = $2, paid_at = now(), updated_at = now()
		 WHERE id = $1 AND status = 'created'`, id, paymentID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (r *Repository) MarkOrderFailed(ctx context.Context, tx pgx.Tx, id uuid.UUID, reason string) error {
	_, err := tx.Exec(ctx, `
		UPDATE payment_orders
		   SET status = 'failed', failure_reason = NULLIF($2,''), updated_at = now()
		 WHERE id = $1 AND status = 'created'`, id, reason)
	return err
}

func (r *Repository) StudentOrders(ctx context.Context, tx pgx.Tx, studentID uuid.UUID, limit int) ([]Order, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	rows, err := tx.Query(ctx, `
		SELECT `+orderCols+orderFrom+`
		 WHERE o.student_id = $1
		 ORDER BY o.created_at DESC LIMIT $2`, studentID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Order
	for rows.Next() {
		o, err := scanOrder(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *o)
	}
	return out, rows.Err()
}

// ─── webhook events ──────────────────────────────────────────────────────────

// RecordEvent inserts the delivery and reports whether it is a duplicate.
//
// ON CONFLICT DO NOTHING on (provider, event_id) is the idempotency guarantee,
// and it is here rather than in Go because two deliveries can land on two API
// replicas in the same instant. No amount of check-then-insert in application
// code resolves that; a unique index does.
func (r *Repository) RecordEvent(ctx context.Context, tx pgx.Tx, provider, eventID, eventType string,
	signatureOK bool, payload []byte, status, errText string) (id uuid.UUID, duplicate bool, err error) {

	err = tx.QueryRow(ctx, `
		INSERT INTO payment_webhook_events
		    (provider, event_id, event_type, signature_ok, payload, status, error)
		VALUES ($1, $2, $3, $4, $5::jsonb, $6, NULLIF($7,''))
		ON CONFLICT (provider, event_id) DO NOTHING
		RETURNING id`,
		provider, eventID, eventType, signatureOK, string(payload), status, errText).Scan(&id)

	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, true, nil
	}
	return id, false, err
}

func (r *Repository) FinishEvent(ctx context.Context, tx pgx.Tx, id uuid.UUID,
	status string, orderID *uuid.UUID, errText string) error {

	_, err := tx.Exec(ctx, `
		UPDATE payment_webhook_events
		   SET status = $2, order_id = $3, error = NULLIF($4,''), processed_at = now()
		 WHERE id = $1`, id, status, orderID, errText)
	return err
}

func (r *Repository) ListEvents(ctx context.Context, tx pgx.Tx, limit int, problemsOnly bool) ([]WebhookEvent, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := tx.Query(ctx, `
		SELECT id, provider, event_id, event_type, order_id, signature_ok,
		       status, COALESCE(error, ''), received_at
		  FROM payment_webhook_events
		 WHERE (NOT $2 OR status IN ('failed', 'rejected'))
		 ORDER BY received_at DESC LIMIT $1`, limit, problemsOnly)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []WebhookEvent
	for rows.Next() {
		var e WebhookEvent
		if err := rows.Scan(&e.ID, &e.Provider, &e.EventID, &e.EventType, &e.OrderID,
			&e.SignatureOK, &e.Status, &e.Error, &e.ReceivedAt); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}
