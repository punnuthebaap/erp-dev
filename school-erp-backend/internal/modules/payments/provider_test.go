package payments

import (
	"errors"
	"net/http"
	"testing"

	"github.com/school-erp/backend/internal/modules/ledger"
)

const secret = "whsec_test_9f3a1c"

func headers(pairs ...string) http.Header {
	h := http.Header{}
	for i := 0; i+1 < len(pairs); i += 2 {
		h.Set(pairs[i], pairs[i+1])
	}
	return h
}

// ─── the registry ────────────────────────────────────────────────────────────

func TestLookupKnownProviders(t *testing.T) {
	for _, name := range []string{"razorpay", "manual"} {
		p, err := Lookup(name)
		if err != nil {
			t.Fatalf("Lookup(%q): %v", name, err)
		}
		if p.Name() != name {
			t.Errorf("Lookup(%q).Name() = %q", name, p.Name())
		}
	}
}

func TestLookupIsCaseAndSpaceInsensitive(t *testing.T) {
	// A school types "Razorpay" into a settings field; that must not be a
	// different provider from the one the webhook route names.
	if _, err := Lookup("  RazorPay "); err != nil {
		t.Errorf("expected a tolerant lookup, got %v", err)
	}
}

func TestLookupUnknownProviderIsAClearRefusal(t *testing.T) {
	_, err := Lookup("cashfree")
	if !errors.Is(err, ErrUnsupportedGwy) {
		t.Fatalf("err = %v, want ErrUnsupportedGwy", err)
	}
	// The name has to be in the message, or an admin cannot tell what they
	// mistyped.
	if !contains(err.Error(), "cashfree") {
		t.Errorf("the refusal should name the provider, got %q", err)
	}
}

func TestSupportedIsSorted(t *testing.T) {
	got := Supported()
	if len(got) < 2 {
		t.Fatalf("expected at least two providers, got %d", len(got))
	}
	for i := 1; i < len(got); i++ {
		if got[i-1].Name > got[i].Name {
			t.Errorf("Supported() is not sorted: %q before %q", got[i-1].Name, got[i].Name)
		}
	}
	for _, p := range got {
		if p.Label == "" {
			t.Errorf("provider %q has no label to show a human", p.Name)
		}
	}
}

// ─── signature verification ──────────────────────────────────────────────────

func TestRazorpayVerifyAcceptsAGenuineSignature(t *testing.T) {
	body := []byte(`{"event":"payment.captured"}`)
	sig := hmacHex(secret, body)

	if err := (Razorpay{}).Verify(secret, body, headers("X-Razorpay-Signature", sig)); err != nil {
		t.Fatalf("a correctly signed delivery must be accepted: %v", err)
	}
}

func TestRazorpayVerifyRejectsTampering(t *testing.T) {
	body := []byte(`{"event":"payment.captured","amount":100}`)
	sig := hmacHex(secret, body)

	// The signature covers the raw bytes, so any edit invalidates it — which is
	// the whole reason the handler must verify before it parses.
	tampered := []byte(`{"event":"payment.captured","amount":1000000}`)
	err := (Razorpay{}).Verify(secret, tampered, headers("X-Razorpay-Signature", sig))
	if !errors.Is(err, ErrBadSignature) {
		t.Errorf("err = %v, want ErrBadSignature", err)
	}
}

func TestRazorpayVerifyRejectsAnotherSchoolsSecret(t *testing.T) {
	body := []byte(`{"event":"payment.captured"}`)
	// Signed with school A's secret, delivered to school B's URL. This is what
	// stops the slug in the URL from being trusted as identity.
	sig := hmacHex("whsec_school_a", body)

	err := (Razorpay{}).Verify("whsec_school_b", body, headers("X-Razorpay-Signature", sig))
	if !errors.Is(err, ErrBadSignature) {
		t.Errorf("err = %v, want ErrBadSignature", err)
	}
}

func TestVerifyRefusesWhenNoSecretIsConfigured(t *testing.T) {
	body := []byte(`{}`)
	for _, p := range []Provider{Razorpay{}, Manual{}} {
		err := p.Verify("", body, headers("X-Razorpay-Signature", "x", "X-Signature", "x"))
		// An unconfigured secret must not mean "accept anything": that is a public
		// endpoint anyone can post payments to.
		if !errors.Is(err, ErrNoSecret) {
			t.Errorf("%s: err = %v, want ErrNoSecret", p.Name(), err)
		}
	}
}

func TestVerifyRejectsAMissingSignatureHeader(t *testing.T) {
	body := []byte(`{}`)
	for _, p := range []Provider{Razorpay{}, Manual{}} {
		if err := p.Verify(secret, body, http.Header{}); !errors.Is(err, ErrBadSignature) {
			t.Errorf("%s: err = %v, want ErrBadSignature", p.Name(), err)
		}
	}
}

func TestManualVerifyRoundTrip(t *testing.T) {
	body := []byte(`{"event":"paid","order_ref":"abc","amount":"1500.00"}`)
	if err := (Manual{}).Verify(secret, body, headers("X-Signature", hmacHex(secret, body))); err != nil {
		t.Fatalf("unexpected: %v", err)
	}
}

// ─── parsing ─────────────────────────────────────────────────────────────────

func TestRazorpayParseCapturedPayment(t *testing.T) {
	body := []byte(`{
	  "event": "payment.captured",
	  "payload": {
	    "payment": { "entity": {
	      "id": "pay_29QQoUBi66xm2f",
	      "order_id": "order_9A33XWu170gUtm",
	      "amount": 1500050,
	      "status": "captured",
	      "notes": { "order_ref": "3f2b9c11-0000-4000-8000-000000000001" }
	    }}
	  }
	}`)

	e, err := (Razorpay{}).Parse(body)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if e.Kind != KindPaid {
		t.Errorf("Kind = %q, want paid", e.Kind)
	}
	// Razorpay sends paise, which is ledger.Money's own unit — read directly,
	// never through a float.
	if e.Amount != ledger.Money(1500050) {
		t.Errorf("Amount = %s, want 15000.50", e.Amount)
	}
	if e.OrderRef != "3f2b9c11-0000-4000-8000-000000000001" {
		t.Errorf("OrderRef = %q — our own reference must survive the round trip", e.OrderRef)
	}
	if e.ProviderPaymentID != "pay_29QQoUBi66xm2f" {
		t.Errorf("ProviderPaymentID = %q", e.ProviderPaymentID)
	}
	if e.ID == "" {
		t.Error("an event with no id could be credited twice")
	}
}

func TestRazorpayParseFallsBackToOrderNotes(t *testing.T) {
	// order.paid carries the reference on the order, not the payment.
	body := []byte(`{
	  "event": "order.paid",
	  "payload": {
	    "payment": { "entity": { "id": "pay_1", "amount": 500000 } },
	    "order":   { "entity": { "id": "order_1", "notes": { "order_ref": "ref-from-order" } } }
	  }
	}`)

	e, err := (Razorpay{}).Parse(body)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if e.OrderRef != "ref-from-order" {
		t.Errorf("OrderRef = %q, want the order's note", e.OrderRef)
	}
	if e.ProviderOrderID != "order_1" {
		t.Errorf("ProviderOrderID = %q", e.ProviderOrderID)
	}
	if e.Kind != KindPaid {
		t.Errorf("order.paid should settle, got %q", e.Kind)
	}
}

func TestRazorpayParseFailure(t *testing.T) {
	body := []byte(`{
	  "event": "payment.failed",
	  "payload": { "payment": { "entity": {
	    "id": "pay_2", "amount": 100000,
	    "error_description": "Card declined by the issuing bank"
	  }}}
	}`)

	e, err := (Razorpay{}).Parse(body)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if e.Kind != KindFailed {
		t.Errorf("Kind = %q, want failed", e.Kind)
	}
	// The reason has to survive: it is what the parent is told.
	if e.Reason == "" {
		t.Error("a failure with no reason leaves nobody able to explain it")
	}
}

// A gateway adds event types continuously. An unknown one must be acknowledged,
// not errored — a 500 makes the gateway retry forever something we will never
// act on.
func TestRazorpayParseIgnoresUnknownEvents(t *testing.T) {
	for _, ev := range []string{"refund.created", "settlement.processed", "payment.dispute.won"} {
		body := []byte(`{"event":"` + ev + `","payload":{"payment":{"entity":{"id":"pay_x"}}}}`)
		e, err := (Razorpay{}).Parse(body)
		if err != nil {
			t.Fatalf("%s: Parse: %v", ev, err)
		}
		if e.Kind != KindIgnored {
			t.Errorf("%s: Kind = %q, want ignored", ev, e.Kind)
		}
	}
}

func TestParseRejectsGarbage(t *testing.T) {
	for _, p := range []Provider{Razorpay{}, Manual{}} {
		if _, err := p.Parse([]byte(`not json`)); !errors.Is(err, ErrUnknownEvent) {
			t.Errorf("%s: err = %v, want ErrUnknownEvent", p.Name(), err)
		}
	}
}

func TestManualParse(t *testing.T) {
	body := []byte(`{
	  "event_id": "evt_1", "event": "paid",
	  "order_ref": "ref-1", "payment_id": "txn_9", "amount": "1500.50"
	}`)

	e, err := (Manual{}).Parse(body)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if e.Kind != KindPaid || e.ID != "evt_1" || e.OrderRef != "ref-1" {
		t.Errorf("unexpected event: %+v", e)
	}
	if e.Amount != ledger.Money(150050) {
		t.Errorf("Amount = %s, want 1500.50", e.Amount)
	}
}

func TestManualParseRejectsABadAmount(t *testing.T) {
	// Three decimal places is refused rather than rounded, exactly as
	// ledger.ParseMoney does everywhere else money is read.
	body := []byte(`{"event":"paid","order_ref":"r","amount":"10.005"}`)
	if _, err := (Manual{}).Parse(body); !errors.Is(err, ErrUnknownEvent) {
		t.Errorf("err = %v, want ErrUnknownEvent", err)
	}
}

func TestManualParseNeedsSomethingToMatchOn(t *testing.T) {
	if _, err := (Manual{}).Parse([]byte(`{"event":"paid"}`)); !errors.Is(err, ErrUnknownEvent) {
		t.Errorf("an event naming no order is unattributable; err = %v", err)
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
