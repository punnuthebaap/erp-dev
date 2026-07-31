package payments

import (
	"encoding/json"
	"net/http"

	"github.com/school-erp/backend/internal/modules/ledger"
)

func init() { Register(Manual{}) }

// Manual is a provider-shaped stand-in with no third party behind it.
//
// It exists for two real situations, not just for tests:
//
//   - A school running its own payment link or a bank's hosted page, which can
//     POST a signed callback but is not one of the branded gateways.
//   - Setting the system up before merchant credentials exist, so the whole
//     online path — order, callback, receipt, ledger posting — can be exercised
//     end to end before a school commits to a provider.
//
// It is a real implementation rather than a test double: the signature is
// checked the same way, and a missing secret is refused the same way. A "skip
// verification in development" flag is exactly the kind of thing that reaches
// production, so there is not one.
type Manual struct{}

func (Manual) Name() string  { return "manual" }
func (Manual) Label() string { return "Manual / bank link" }

func (Manual) Verify(secret string, body []byte, h http.Header) error {
	if secret == "" {
		return ErrNoSecret
	}
	got := h.Get("X-Signature")
	if got == "" {
		return ErrBadSignature
	}
	if !equalHMAC(got, hmacHex(secret, body)) {
		return ErrBadSignature
	}
	return nil
}

type manualEvent struct {
	EventID   string `json:"event_id"`
	Event     string `json:"event"`
	OrderRef  string `json:"order_ref"`
	PaymentID string `json:"payment_id"`
	// Rupees as a decimal string, matching how money crosses every other
	// boundary in this codebase — never a float.
	Amount string `json:"amount"`
	Reason string `json:"reason"`
}

func (Manual) Parse(body []byte) (Event, error) {
	var m manualEvent
	if err := json.Unmarshal(body, &m); err != nil {
		return Event{}, ErrUnknownEvent
	}
	if m.OrderRef == "" && m.PaymentID == "" {
		return Event{}, ErrUnknownEvent
	}

	e := Event{
		ID:                m.EventID,
		Type:              m.Event,
		OrderRef:          m.OrderRef,
		ProviderPaymentID: m.PaymentID,
		Reason:            m.Reason,
	}
	if m.Amount != "" {
		amt, err := ledger.ParseMoney(m.Amount)
		if err != nil {
			return Event{}, ErrUnknownEvent
		}
		e.Amount = amt
	}

	switch m.Event {
	case "payment.paid", "paid", "success":
		e.Kind = KindPaid
	case "payment.failed", "failed":
		e.Kind = KindFailed
	default:
		e.Kind = KindIgnored
	}

	if e.ID == "" {
		e.ID = m.Event + ":" + m.OrderRef
	}
	return e, nil
}
