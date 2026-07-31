package payments

import (
	"time"

	"github.com/google/uuid"

	"github.com/school-erp/backend/internal/modules/ledger"
)

// Gateway is one school's merchant configuration.
//
// The secrets are absent from this struct on purpose. They are not "omitted from
// the JSON" — the repository never selects them into it, so there is no path by
// which a read endpoint can leak one even if someone later adds a field to the
// response. Only the webhook verifier loads them, by a separate query.
type Gateway struct {
	ID          uuid.UUID  `json:"id"`
	Provider    string     `json:"provider"`
	Label       string     `json:"label"`
	DisplayName string     `json:"display_name"`
	BranchID    *uuid.UUID `json:"branch_id,omitempty"`

	// Public by design: this goes to the browser to open a checkout.
	KeyID string `json:"key_id"`
	// Whether the secrets are set, without revealing them — a settings screen has
	// to be able to say "configured" without being able to show what.
	HasSecret        bool `json:"has_secret"`
	HasWebhookSecret bool `json:"has_webhook_secret"`

	PaymentModeID *uuid.UUID `json:"payment_mode_id,omitempty"`
	IsTest        bool       `json:"is_test"`
	IsActive      bool       `json:"is_active"`

	// The URL to paste into the gateway's dashboard, built for this school so
	// nobody has to assemble it by hand and get the slug wrong.
	WebhookURL string    `json:"webhook_url,omitempty"`
	UpdatedAt  time.Time `json:"updated_at"`
}

type GatewayRequest struct {
	Provider    string     `json:"provider" binding:"required,min=2,max=32"`
	DisplayName string     `json:"display_name"`
	BranchID    *uuid.UUID `json:"branch_id"`

	// Omitted = leave as it is. Sending "" clears it. That distinction matters:
	// a settings form that round-trips a masked secret must not blank it.
	KeyID         *string    `json:"key_id"`
	KeySecret     *string    `json:"key_secret"`
	WebhookSecret *string    `json:"webhook_secret"`
	PaymentModeID *uuid.UUID `json:"payment_mode_id"`
	IsTest        *bool      `json:"is_test"`
	IsActive      *bool      `json:"is_active"`
}

// Order is what a parent intends to pay, recorded before they leave for the
// gateway.
type Order struct {
	ID        uuid.UUID `json:"id"`
	BranchID  uuid.UUID `json:"branch_id"`
	StudentID uuid.UUID `json:"student_id"`
	SessionID uuid.UUID `json:"session_id"`

	GatewayID       *uuid.UUID `json:"gateway_id,omitempty"`
	Provider        string     `json:"provider"`
	ProviderOrderID string     `json:"provider_order_id,omitempty"`

	Amount      ledger.Money        `json:"amount"`
	Allocations []AllocationRequest `json:"allocations,omitempty"`

	Status        string     `json:"status"`
	FailureReason string     `json:"failure_reason,omitempty"`
	PaymentID     *uuid.UUID `json:"payment_id,omitempty"`
	ReceiptNo     string     `json:"receipt_no,omitempty"`

	CreatedAt time.Time  `json:"created_at"`
	PaidAt    *time.Time `json:"paid_at,omitempty"`
}

// AllocationRequest mirrors the fees package's shape rather than importing it,
// so the order can be stored as JSON without dragging a dependency through the
// database layer.
type AllocationRequest struct {
	InvoiceID uuid.UUID    `json:"invoice_id"`
	Amount    ledger.Money `json:"amount"`
}

type CreateOrderRequest struct {
	StudentID   uuid.UUID           `json:"student_id" binding:"required"`
	Amount      ledger.Money        `json:"amount"`
	Allocations []AllocationRequest `json:"allocations"`
}

// Checkout is what the browser needs to open a gateway's payment sheet.
type Checkout struct {
	Order    Order  `json:"order"`
	Provider string `json:"provider"`
	// The publishable key. Never the secret.
	KeyID string `json:"key_id"`
	// Paise, because that is what every Indian gateway's SDK expects, and
	// converting in the client is where a float error would creep back in.
	AmountPaise int64  `json:"amount_paise"`
	Currency    string `json:"currency"`
	IsTest      bool   `json:"is_test"`
	StudentName string `json:"student_name"`
	SchoolName  string `json:"school_name,omitempty"`
	// Echoed back by the gateway so a webhook can be attributed without trusting
	// anything the payer could have edited.
	OrderRef string `json:"order_ref"`
}

// WebhookEvent is one delivery, as recorded.
type WebhookEvent struct {
	ID          uuid.UUID  `json:"id"`
	Provider    string     `json:"provider"`
	EventID     string     `json:"event_id"`
	EventType   string     `json:"event_type"`
	OrderID     *uuid.UUID `json:"order_id,omitempty"`
	SignatureOK bool       `json:"signature_ok"`
	Status      string     `json:"status"`
	Error       string     `json:"error,omitempty"`
	ReceivedAt  time.Time  `json:"received_at"`
}

// Result is what the webhook handler reports back. Almost always a 200: the
// point is to tell the gateway "delivered", and to record the truth here.
type Result struct {
	Status    string     `json:"status"`
	EventID   string     `json:"event_id,omitempty"`
	OrderID   *uuid.UUID `json:"order_id,omitempty"`
	PaymentID *uuid.UUID `json:"payment_id,omitempty"`
	ReceiptNo string     `json:"receipt_no,omitempty"`
}
