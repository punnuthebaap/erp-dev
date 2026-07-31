// Package payments takes fees online.
//
// It deliberately does not settle money itself. A verified webhook ends by
// calling fees.Collect — the same function the counter uses — so an online
// receipt is numbered, allocated, posted to the ledger and cancellable exactly
// like a cash one. A second settlement path would be a second set of rules to
// keep in step with the first, and they would drift the first time one of them
// was changed.
package payments

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"

	"github.com/school-erp/backend/internal/modules/ledger"
)

// Provider is everything this system needs to know about one gateway.
//
// Adding Cashfree, PayU or Stripe is a new file implementing this interface plus
// one Register call — no changes to the handler, the service, the schema or the
// UI. That is the point: a school's choice of gateway is not something anyone
// should have to redeploy the product to accommodate.
type Provider interface {
	// Name is the value stored in payment_gateways.provider.
	Name() string

	// Label is what a human sees when choosing one.
	Label() string

	// Verify authenticates a delivery against the school's own webhook secret.
	// It receives the RAW body — not a re-serialised struct, because any
	// reordering of JSON keys changes the bytes the signature was computed over.
	Verify(secret string, body []byte, h http.Header) error

	// Parse reads a delivery into the shape this system acts on. It must not
	// assume the event is one it cares about; unknown types come back with
	// Kind == KindIgnored so the handler can log and 200 them.
	Parse(body []byte) (Event, error)
}

// Kind is what a delivery means to us, reduced to the three cases that matter.
type Kind string

const (
	KindPaid    Kind = "paid"
	KindFailed  Kind = "failed"
	KindIgnored Kind = "ignored"
)

// Event is a gateway delivery, normalised.
type Event struct {
	// ID is the gateway's own event identifier. It is the delivery idempotency
	// key and must be stable across retries of the same event — that stability is
	// the entire reason a redelivery cannot be credited twice.
	ID   string
	Type string
	Kind Kind

	// OrderRef is our payment_orders.id, echoed back by the gateway in whatever
	// passthrough field it offers (Razorpay notes, Stripe metadata). Preferred
	// over the gateway's own order id because it is ours and cannot collide.
	OrderRef string
	// ProviderOrderID is the gateway's id for the order, used when OrderRef is
	// missing — an order created outside our flow, say.
	ProviderOrderID string
	// ProviderPaymentID identifies the money itself, and is what goes on the
	// receipt as its reference.
	ProviderPaymentID string

	Amount ledger.Money
	Reason string
}

var (
	ErrBadSignature   = errors.New("webhook signature does not match")
	ErrNoSecret       = errors.New("no webhook secret is configured for this gateway")
	ErrUnknownEvent   = errors.New("unrecognised webhook payload")
	ErrUnsupportedGwy = errors.New("this build does not support that payment provider")
)

// ─── registry ────────────────────────────────────────────────────────────────

var registry = map[string]Provider{}

// Register adds a provider. Called from each provider's init, so the set of
// supported gateways is the set of files in this package.
func Register(p Provider) { registry[p.Name()] = p }

// Lookup returns the implementation for a provider name.
//
// A school naming a provider this build has not implemented gets a clear
// refusal rather than a constraint violation — which is why the column has no
// CHECK. Shipping a migration before a school can even attempt a new gateway
// would put us back in the way.
func Lookup(name string) (Provider, error) {
	p, ok := registry[strings.ToLower(strings.TrimSpace(name))]
	if !ok {
		return nil, fmt.Errorf("%w: %q", ErrUnsupportedGwy, name)
	}
	return p, nil
}

// Supported lists what this build can verify, for the configuration screen. The
// UI renders this rather than a hard-coded list, so a provider added in Go
// appears in the dropdown with no client change.
func Supported() []ProviderInfo {
	out := make([]ProviderInfo, 0, len(registry))
	for _, p := range registry {
		out = append(out, ProviderInfo{Name: p.Name(), Label: p.Label()})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

type ProviderInfo struct {
	Name  string `json:"name"`
	Label string `json:"label"`
}

// ─── shared signature helpers ────────────────────────────────────────────────

// hmacHex is the scheme most gateways use: HMAC-SHA256 over the raw body, hex.
func hmacHex(secret string, body []byte) string {
	m := hmac.New(sha256.New, []byte(secret))
	m.Write(body)
	return hex.EncodeToString(m.Sum(nil))
}

// equalHMAC compares in constant time.
//
// hmac.Equal rather than == is not superstition here: a byte-by-byte comparison
// that returns early leaks, through timing, how much of a guessed signature was
// correct, which turns forgery into a few thousand requests instead of a
// brute-force of the whole space. The endpoint is public and unauthenticated,
// so it is exactly the one that gets probed.
func equalHMAC(a, b string) bool {
	return hmac.Equal([]byte(a), []byte(b))
}
