package payments

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/school-erp/backend/internal/httpx"
	"github.com/school-erp/backend/internal/modules/fees"
)

// Collector is the narrow slice of the fees module this package needs.
//
// An interface rather than the concrete service so the dependency runs one way:
// fees knows nothing about gateways, and this package cannot reach past Collect
// into fee internals. Settlement is emphatically *not* reimplemented here — an
// online receipt goes through the same numbering, allocation, policy checks and
// ledger posting as a cash one.
type Collector interface {
	Collect(ctx context.Context, tx pgx.Tx, actor *httpx.Actor, req fees.CollectRequest) (*fees.Payment, error)
}

type Service struct {
	repo    *Repository
	fees    Collector
	baseURL string
}

func NewService(r *Repository, c Collector, baseURL string) *Service {
	return &Service{repo: r, fees: c, baseURL: strings.TrimRight(baseURL, "/")}
}

// ─── configuration ───────────────────────────────────────────────────────────

// Providers is what this build can actually verify. The settings screen renders
// this rather than a hard-coded list, so a gateway added in Go appears in the
// dropdown with no client change.
func (s *Service) Providers() []ProviderInfo { return Supported() }

func (s *Service) Gateways(ctx context.Context, tx pgx.Tx, actor *httpx.Actor, slug string) ([]Gateway, error) {
	out, err := s.repo.ListGateways(ctx, tx, httpx.BranchFilter(actor, "fee.manage"))
	if err != nil {
		return nil, err
	}
	for i := range out {
		out[i].Label = labelFor(out[i].Provider)
		out[i].WebhookURL = s.webhookURL(out[i].Provider, slug)
	}
	return out, nil
}

// webhookURL is the address to paste into a gateway's dashboard.
//
// Built here rather than left to an admin because the slug is what routes a
// delivery to the right school, and a typo in it produces a signature failure
// that is genuinely hard to diagnose from the gateway's end.
func (s *Service) webhookURL(provider, slug string) string {
	if s.baseURL == "" || slug == "" {
		return ""
	}
	return fmt.Sprintf("%s/api/v1/webhooks/payments/%s/%s", s.baseURL, provider, slug)
}

func labelFor(provider string) string {
	if p, err := Lookup(provider); err == nil {
		return p.Label()
	}
	return provider
}

func (s *Service) SaveGateway(ctx context.Context, tx pgx.Tx, actor *httpx.Actor,
	slug string, req GatewayRequest) (*Gateway, error) {

	req.Provider = strings.ToLower(strings.TrimSpace(req.Provider))
	// Refused up front, with the provider named, rather than accepted and then
	// silently failing every delivery months later when a parent finally pays.
	if _, err := Lookup(req.Provider); err != nil {
		return nil, httpx.Invalid(
			fmt.Sprintf("This build does not support %q. Supported: %s",
				req.Provider, strings.Join(providerNames(), ", ")),
			map[string]string{"provider": "unsupported"})
	}

	// A branch-scoped user configures their own branch, whatever the body says.
	if scoped := httpx.BranchFilter(actor, "fee.manage"); scoped != nil {
		req.BranchID = scoped
	}

	// Turning a gateway on without the secret that authenticates its callbacks
	// would leave a public endpoint that cannot tell a real payment from a forged
	// one. Checked before the write so the school is never briefly in that state.
	if req.IsActive != nil && *req.IsActive {
		if err := s.assertVerifiable(ctx, tx, req); err != nil {
			return nil, err
		}
	}

	id, err := s.repo.SaveGateway(ctx, tx, req)
	if err != nil {
		return nil, err
	}
	g, err := s.repo.GetGateway(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	g.Label = labelFor(g.Provider)
	g.WebhookURL = s.webhookURL(g.Provider, slug)
	return g, nil
}

func (s *Service) assertVerifiable(ctx context.Context, tx pgx.Tx, req GatewayRequest) error {
	if req.WebhookSecret != nil && *req.WebhookSecret != "" {
		return nil
	}
	// Not being sent one is fine if one is already stored.
	existing, err := s.repo.ListGateways(ctx, tx, nil)
	if err != nil {
		return err
	}
	for _, g := range existing {
		if g.Provider == req.Provider && sameBranch(g.BranchID, req.BranchID) && g.HasWebhookSecret {
			return nil
		}
	}
	return httpx.Invalid(
		"Set the webhook secret before activating this gateway — without it, callbacks cannot be verified and would have to be refused",
		map[string]string{"webhook_secret": "required"})
}

func sameBranch(a, b *uuid.UUID) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

func providerNames() []string {
	out := make([]string, 0)
	for _, p := range Supported() {
		out = append(out, p.Name)
	}
	return out
}

// ─── starting a payment ──────────────────────────────────────────────────────

// CreateOrder records what a parent intends to pay, before they leave for the
// gateway.
//
// Written first on purpose: a webhook for a payment we had never heard of is
// unattributable, and that is exactly the message that arrives at 2am. With the
// row already present, an unknown order is a fact worth alerting on rather than
// a guess.
func (s *Service) CreateOrder(ctx context.Context, tx pgx.Tx, actor *httpx.Actor,
	req CreateOrderRequest) (*Checkout, error) {

	if !req.Amount.IsPositive() {
		return nil, httpx.Invalid("The amount must be more than zero",
			map[string]string{"amount": "must_be_positive"})
	}

	// 'own' scope applies: a parent may start a payment for their own child and
	// for nobody else. Out of scope is a 404, so ids cannot be probed.
	visible, err := s.studentVisible(ctx, tx, actor, req.StudentID)
	if err != nil {
		return nil, err
	}
	if !visible {
		return nil, httpx.ErrNotFound
	}

	var (
		branchID    uuid.UUID
		studentName string
	)
	if err := tx.QueryRow(ctx, `
		SELECT branch_id, trim(first_name || ' ' || COALESCE(last_name, ''))
		  FROM students WHERE id = $1 AND status = 'active'`, req.StudentID,
	).Scan(&branchID, &studentName); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, httpx.ErrNotFound
		}
		return nil, err
	}

	var sessionID uuid.UUID
	if err := tx.QueryRow(ctx,
		`SELECT id FROM academic_sessions WHERE is_active`).Scan(&sessionID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, httpx.NewError(http.StatusConflict, "no_active_session",
				"No academic session is active")
		}
		return nil, err
	}

	gateway, err := s.repo.ActiveGateway(ctx, tx, branchID)
	if errors.Is(err, ErrNotFound) {
		return nil, httpx.NewError(http.StatusConflict, "no_gateway",
			"This school has not set up online payment yet")
	}
	if err != nil {
		return nil, err
	}

	order := Order{
		BranchID:    branchID,
		StudentID:   req.StudentID,
		SessionID:   sessionID,
		GatewayID:   &gateway.ID,
		Provider:    gateway.Provider,
		Amount:      req.Amount,
		Allocations: req.Allocations,
	}
	id, err := s.repo.CreateOrder(ctx, tx, order, &actor.UserID)
	if err != nil {
		return nil, err
	}
	order.ID = id
	order.Status = "created"

	return &Checkout{
		Order:    order,
		Provider: gateway.Provider,
		KeyID:    gateway.KeyID,
		// Paise, because that is the unit every Indian gateway SDK expects.
		// Converting in the browser is where a float error would creep back in
		// after all the care taken to keep money exact.
		AmountPaise: int64(req.Amount),
		Currency:    "INR",
		IsTest:      gateway.IsTest,
		StudentName: studentName,
		OrderRef:    id.String(),
	}, nil
}

func (s *Service) studentVisible(ctx context.Context, tx pgx.Tx, actor *httpx.Actor, studentID uuid.UUID) (bool, error) {
	if !httpx.IsOwnScope(actor, "fee.read") {
		// A staff user is still confined to their branch by the filter applied at
		// every write below.
		var ok bool
		err := tx.QueryRow(ctx, `
			SELECT EXISTS (SELECT 1 FROM students
			                WHERE id = $1 AND ($2::uuid IS NULL OR branch_id = $2))`,
			studentID, httpx.BranchFilter(actor, "fee.read")).Scan(&ok)
		return ok, err
	}
	var ok bool
	err := tx.QueryRow(ctx, `
		SELECT EXISTS (
		    SELECT 1 FROM students s
		     WHERE s.id = $1
		       AND (s.user_id = $2
		            OR EXISTS (SELECT 1 FROM guardians g
		                        WHERE g.student_id = s.id AND g.user_id = $2)))`,
		studentID, actor.UserID).Scan(&ok)
	return ok, err
}

func (s *Service) Orders(ctx context.Context, tx pgx.Tx, actor *httpx.Actor, studentID uuid.UUID) ([]Order, error) {
	visible, err := s.studentVisible(ctx, tx, actor, studentID)
	if err != nil {
		return nil, err
	}
	if !visible {
		return nil, httpx.ErrNotFound
	}
	return s.repo.StudentOrders(ctx, tx, studentID, 20)
}

func (s *Service) Events(ctx context.Context, tx pgx.Tx, limit int, problemsOnly bool) ([]WebhookEvent, error) {
	return s.repo.ListEvents(ctx, tx, limit, problemsOnly)
}

// ─── the webhook ─────────────────────────────────────────────────────────────

// HandleWebhook processes one gateway delivery.
//
// The order of operations is the whole design, and each step exists because
// skipping it breaks something specific:
//
//  1. **Verify before parsing.** The signature covers raw bytes. Parsing first
//     would mean acting on numbers an attacker chose.
//  2. **Record the delivery, verified or not.** A rejected delivery is the only
//     evidence of a key rotation gone wrong, or of someone probing the endpoint.
//  3. **Let the unique index decide duplication.** Two deliveries can land on two
//     replicas at the same instant; only the database can adjudicate that.
//  4. **Settle through fees.Collect**, keyed on the gateway's payment id, so two
//     *different* events about one payment still credit it once.
//
// It returns an error only when the gateway should retry. Everything else — a
// bad signature, an unknown order, an event type we ignore — is recorded and
// answered 200, because a gateway that retries forever on something we will
// never accept is a self-inflicted outage.
func (s *Service) HandleWebhook(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID,
	providerName string, body []byte, header http.Header) (*Result, error) {

	provider, err := Lookup(providerName)
	if err != nil {
		return &Result{Status: "unsupported_provider"}, nil
	}

	candidates, err := s.repo.ActiveSecrets(ctx, tx, provider.Name())
	if err != nil {
		return nil, err
	}
	if len(candidates) == 0 {
		s.record(ctx, tx, provider.Name(), body, header, "rejected",
			"no active gateway is configured for this provider")
		return &Result{Status: "not_configured"}, nil
	}

	// Try each active gateway's secret. A chain with per-campus merchant accounts
	// has a few; a single school has one. Which one matched also tells us which
	// branch the money belongs to, without trusting the payload for it.
	var matched *GatewaySecret
	for i := range candidates {
		if err := provider.Verify(candidates[i].WebhookSecret, body, header); err == nil {
			matched = &candidates[i]
			break
		}
	}
	if matched == nil {
		// Recorded, not silently dropped: this row is the only way to answer
		// "the gateway says it delivered and we have no payment".
		s.record(ctx, tx, provider.Name(), body, header, "rejected", ErrBadSignature.Error())
		return &Result{Status: "invalid_signature"}, nil
	}

	event, err := provider.Parse(body)
	if err != nil {
		s.record(ctx, tx, provider.Name(), body, header, "rejected", err.Error())
		return &Result{Status: "unparseable"}, nil
	}

	eventID := preferredEventID(event, header)
	eventRowID, duplicate, err := s.repo.RecordEvent(ctx, tx, provider.Name(), eventID,
		event.Type, true, body, "received", "")
	if err != nil {
		return nil, err
	}
	if duplicate {
		// The gateway retried. Answer 200 so it stops, and credit nothing.
		return &Result{Status: "duplicate", EventID: eventID}, nil
	}

	if event.Kind == KindIgnored {
		_ = s.repo.FinishEvent(ctx, tx, eventRowID, "ignored", nil, "")
		return &Result{Status: "ignored", EventID: eventID}, nil
	}

	order, err := s.findOrder(ctx, tx, provider.Name(), event)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return nil, err
	}
	if order == nil {
		_ = s.repo.FinishEvent(ctx, tx, eventRowID, "failed", nil,
			"no matching payment order: ref="+event.OrderRef+" provider_order="+event.ProviderOrderID)
		// Not an error to the gateway: retrying will not make the order appear.
		// It is left as 'failed' precisely so somebody looks at it.
		return &Result{Status: "unmatched_order", EventID: eventID}, nil
	}

	if event.Kind == KindFailed {
		if err := s.repo.MarkOrderFailed(ctx, tx, order.ID, event.Reason); err != nil {
			return nil, err
		}
		_ = s.repo.FinishEvent(ctx, tx, eventRowID, "processed", &order.ID, event.Reason)
		return &Result{Status: "failed", EventID: eventID, OrderID: &order.ID}, nil
	}

	if order.Status == "paid" {
		// A second, differently-named event about a payment already settled.
		_ = s.repo.FinishEvent(ctx, tx, eventRowID, "duplicate", &order.ID, "")
		return &Result{Status: "already_settled", EventID: eventID, OrderID: &order.ID,
			PaymentID: order.PaymentID, ReceiptNo: order.ReceiptNo}, nil
	}

	payment, err := s.settle(ctx, tx, tenantID, provider.Name(), matched, order, event)
	if err != nil {
		// A real failure — the ledger refused, or the database is unhappy. This is
		// the one case worth a non-2xx: the gateway should try again.
		_ = s.repo.FinishEvent(ctx, tx, eventRowID, "failed", &order.ID, err.Error())
		return nil, err
	}

	if err := s.repo.MarkOrderPaid(ctx, tx, order.ID, payment.ID); err != nil && !errors.Is(err, ErrNotFound) {
		return nil, err
	}
	if err := s.repo.FinishEvent(ctx, tx, eventRowID, "processed", &order.ID, ""); err != nil {
		return nil, err
	}

	return &Result{
		Status: "settled", EventID: eventID, OrderID: &order.ID,
		PaymentID: &payment.ID, ReceiptNo: payment.ReceiptNo,
	}, nil
}

// settle turns a verified payment into a receipt, through the same path the
// counter uses.
func (s *Service) settle(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, providerName string,
	gateway *GatewaySecret, order *Order, event Event) (*fees.Payment, error) {

	mode, err := s.onlineMode(ctx, tx, gateway, order.BranchID)
	if err != nil {
		return nil, err
	}

	// The amount the gateway says it took, not the amount the order asked for. A
	// partial capture is real, and billing the intended figure would credit money
	// nobody received.
	amount := event.Amount
	if !amount.IsPositive() {
		amount = order.Amount
	}

	allocations := make([]fees.AllocationRequest, 0, len(order.Allocations))
	for _, a := range order.Allocations {
		allocations = append(allocations, fees.AllocationRequest{
			InvoiceID: a.InvoiceID, Amount: a.Amount,
		})
	}
	// A partial capture invalidates an allocation chosen against the full amount;
	// falling back to oldest-first is the honest answer rather than forcing a
	// split that no longer adds up.
	if amount != order.Amount {
		allocations = nil
	}

	reference := event.ProviderPaymentID
	if reference == "" {
		reference = event.ProviderOrderID
	}

	// Keyed on the PAYMENT, not the event: two different event types about one
	// capture must produce one receipt.
	idempotencyKey := providerName + ":" + event.ProviderPaymentID
	if event.ProviderPaymentID == "" {
		idempotencyKey = providerName + ":order:" + order.ID.String()
	}

	// The parent is the acting user — for an online payment that is literally who
	// collected it. Falls back to the order's absence of a creator only in flows
	// that had none.
	by, err := s.repo.OrderCreatedBy(ctx, tx, order.ID)
	if err != nil {
		return nil, err
	}
	actor := &httpx.Actor{
		// The tenant is passed in from the handler, which resolved it from the
		// URL slug. Set explicitly rather than left nil, because a nil TenantID
		// means *platform admin* to httpx.Actor, and a webhook is emphatically not
		// that.
		TenantID: &tenantID,
		// School scope, no branch: a webhook is the school itself acting, and the
		// branch is already fixed by the order rather than by the caller.
		Permissions: map[string]string{"fee.collect": "school", "fee.read": "school"},
	}
	if by != nil {
		actor.UserID = *by
	}

	return s.fees.Collect(ctx, tx, actor, fees.CollectRequest{
		StudentID:      order.StudentID,
		PaymentModeID:  mode,
		Amount:         amount,
		Reference:      reference,
		Remarks:        "Online payment via " + labelFor(providerName),
		Allocations:    allocations,
		IdempotencyKey: idempotencyKey,
	})
}

// onlineMode is the payment_modes row an online receipt is booked under: the one
// the gateway names, or the school's own is_online mode. Either way it is a row
// the school can edit, so online money lands in the account it chose.
func (s *Service) onlineMode(ctx context.Context, tx pgx.Tx, gateway *GatewaySecret, branchID uuid.UUID) (uuid.UUID, error) {
	if gateway.PaymentModeID != nil {
		return *gateway.PaymentModeID, nil
	}
	var id uuid.UUID
	err := tx.QueryRow(ctx, `
		SELECT id FROM payment_modes
		 WHERE is_online AND is_active AND (branch_id = $1 OR branch_id IS NULL)
		 ORDER BY branch_id NULLS LAST, sort_order
		 LIMIT 1`, branchID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, fmt.Errorf("no active online payment mode is configured for this branch")
	}
	return id, err
}

func (s *Service) findOrder(ctx context.Context, tx pgx.Tx, providerName string, event Event) (*Order, error) {
	// Our own reference first: it came from us, so it cannot collide with another
	// school's ids and does not depend on the gateway's numbering.
	if event.OrderRef != "" {
		if id, err := uuid.Parse(event.OrderRef); err == nil {
			o, err := s.repo.GetOrder(ctx, tx, id)
			if err == nil {
				return o, nil
			}
			if !errors.Is(err, ErrNotFound) {
				return nil, err
			}
		}
	}
	o, err := s.repo.OrderByProviderID(ctx, tx, providerName, event.ProviderOrderID)
	if errors.Is(err, ErrNotFound) {
		return nil, nil
	}
	return o, err
}

// preferredEventID uses the gateway's own delivery id when it sends one, since
// that is the identifier it deduplicates on at its end too.
func preferredEventID(e Event, h http.Header) string {
	for _, key := range []string{"X-Razorpay-Event-Id", "Webhook-Id", "X-Event-Id"} {
		if v := h.Get(key); v != "" {
			return v
		}
	}
	return e.ID
}

// record writes a delivery that never got as far as having an event id.
//
// The synthetic id keeps the unique index meaningful: two forged deliveries with
// identical bodies are the same evidence, and a rejected delivery must never
// collide with a real event id.
func (s *Service) record(ctx context.Context, tx pgx.Tx, provider string,
	body []byte, header http.Header, status, errText string) {

	id := preferredEventID(Event{}, header)
	if id == "" {
		id = "unverified:" + hmacHex("", body)[:32]
	}
	_, _, _ = s.repo.RecordEvent(ctx, tx, provider, id, "", false, body, status, errText)
}
