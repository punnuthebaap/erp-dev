package payments

import (
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/school-erp/backend/internal/modules/ledger"
)

func init() { Register(Razorpay{}) }

// Razorpay is the dominant gateway for Indian schools, so it is the one
// implemented first.
//
// Webhook authentication is HMAC-SHA256 over the raw request body, keyed with
// the webhook secret set in the Razorpay dashboard, hex-encoded, sent as
// X-Razorpay-Signature.
type Razorpay struct{}

func (Razorpay) Name() string  { return "razorpay" }
func (Razorpay) Label() string { return "Razorpay" }

func (Razorpay) Verify(secret string, body []byte, h http.Header) error {
	if secret == "" {
		// Refused rather than skipped. A gateway with no secret configured means
		// an endpoint anyone on the internet can post payments to, and "we hadn't
		// finished setting it up" is not a state that should quietly accept money.
		return ErrNoSecret
	}
	got := h.Get("X-Razorpay-Signature")
	if got == "" {
		return ErrBadSignature
	}
	if !equalHMAC(got, hmacHex(secret, body)) {
		return ErrBadSignature
	}
	return nil
}

// razorpayEnvelope is only the subset acted on. Deliberately partial: a gateway
// adds fields continuously, and a struct that mirrored the whole payload would
// need editing every time one appeared. The full body is stored as jsonb anyway.
type razorpayEnvelope struct {
	Event   string `json:"event"`
	Payload struct {
		Payment struct {
			Entity struct {
				ID       string            `json:"id"`
				OrderID  string            `json:"order_id"`
				Amount   json.Number       `json:"amount"` // paise, as Razorpay sends it
				Status   string            `json:"status"`
				Notes    map[string]string `json:"notes"`
				ErrorDsc string            `json:"error_description"`
			} `json:"entity"`
		} `json:"payment"`
		Order struct {
			Entity struct {
				ID    string            `json:"id"`
				Notes map[string]string `json:"notes"`
			} `json:"entity"`
		} `json:"order"`
	} `json:"payload"`
}

func (Razorpay) Parse(body []byte) (Event, error) {
	var env razorpayEnvelope
	if err := json.Unmarshal(body, &env); err != nil {
		return Event{}, ErrUnknownEvent
	}

	p := env.Payload.Payment.Entity
	e := Event{
		Type:              env.Event,
		ProviderPaymentID: p.ID,
		ProviderOrderID:   p.OrderID,
		Reason:            p.ErrorDsc,
	}

	// Our own order id, echoed back through notes. Preferred over Razorpay's
	// order id because it is ours: it cannot collide with another school's, and
	// it survives an order created outside the dashboard flow.
	if ref, ok := p.Notes["order_ref"]; ok {
		e.OrderRef = ref
	} else if ref, ok := env.Payload.Order.Entity.Notes["order_ref"]; ok {
		e.OrderRef = ref
	}
	if e.ProviderOrderID == "" {
		e.ProviderOrderID = env.Payload.Order.Entity.ID
	}

	// Razorpay sends paise as an integer, which is exactly ledger.Money's unit —
	// so this is a direct read, never a float multiplication.
	if p.Amount != "" {
		if paise, err := strconv.ParseInt(p.Amount.String(), 10, 64); err == nil {
			e.Amount = ledger.Money(paise)
		}
	}

	switch env.Event {
	case "payment.captured", "order.paid":
		e.Kind = KindPaid
	case "payment.failed":
		e.Kind = KindFailed
	default:
		// Refunds, settlements, disputes and everything Razorpay adds next. Logged
		// and acknowledged rather than errored: a 500 makes a gateway retry an
		// event we were never going to act on, forever.
		e.Kind = KindIgnored
	}

	// An event id is required — it is the delivery idempotency key. Razorpay does
	// send x-razorpay-event-id as a header, but the payment id is the stable
	// per-payment identifier and is what makes two deliveries of one capture
	// collide. The handler prefers the header when present.
	if e.ID == "" {
		e.ID = env.Event + ":" + p.ID
	}
	return e, nil
}
