package ledger

import (
	"encoding/json"
	"testing"
)

func TestParseMoney(t *testing.T) {
	cases := []struct {
		in   string
		want Money
	}{
		{"0", 0},
		{"0.00", 0},
		{"1500", 150000},
		{"1500.00", 150000},
		{"1500.5", 150050},
		{"1500.50", 150050},
		{"0.01", 1},
		{"0.1", 10},
		{"-250.75", -25075},
		{"+250.75", 25075},
		{"  1500.50  ", 150050},
		{"999999999999.99", 99999999999999},
	}
	for _, c := range cases {
		got, err := ParseMoney(c.in)
		if err != nil {
			t.Fatalf("ParseMoney(%q) errored: %v", c.in, err)
		}
		if got != c.want {
			t.Fatalf("ParseMoney(%q) = %d paise, want %d", c.in, got, c.want)
		}
	}
}

// Rounding here would mean a total that does not equal the sum of its lines, and
// nobody would find out until a parent added up their own receipts.
func TestParseMoneyRejectsExcessPrecision(t *testing.T) {
	for _, in := range []string{"10.005", "1.234", "0.001"} {
		if _, err := ParseMoney(in); err == nil {
			t.Fatalf("ParseMoney(%q) should have been rejected, not rounded", in)
		}
	}
}

func TestParseMoneyRejectsJunk(t *testing.T) {
	for _, in := range []string{
		"", "   ", "abc", "1,500.00", "₹1500", "1.5.2", "1e3", ".50", "-", "+", "1500.",
	} {
		if _, err := ParseMoney(in); err == nil {
			t.Fatalf("ParseMoney(%q) should have failed", in)
		}
	}
}

func TestParseMoneyRejectsOverflow(t *testing.T) {
	if _, err := ParseMoney("99999999999999999999"); err == nil {
		t.Fatal("expected an out-of-range error rather than a wrapped value")
	}
}

func TestMoneyStringRoundTrips(t *testing.T) {
	for _, in := range []string{
		"0.00", "1500.00", "1500.50", "0.01", "-250.75", "999999999999.99",
	} {
		m, err := ParseMoney(in)
		if err != nil {
			t.Fatalf("ParseMoney(%q): %v", in, err)
		}
		if got := m.String(); got != in {
			t.Fatalf("round trip of %q gave %q", in, got)
		}
	}
}

// The bug this whole type exists to prevent.
func TestMoneyArithmeticIsExact(t *testing.T) {
	a, _ := ParseMoney("0.10")
	b, _ := ParseMoney("0.20")
	if got := (a + b).String(); got != "0.30" {
		t.Fatalf("0.10 + 0.20 = %s, want 0.30", got)
	}

	// A hundred instalments of ₹333.33 must total exactly ₹33,333.00.
	inst, _ := ParseMoney("333.33")
	var total Money
	for i := 0; i < 100; i++ {
		total += inst
	}
	if got := total.String(); got != "33333.00" {
		t.Fatalf("100 x 333.33 = %s, want 33333.00", got)
	}
}

// JSON must not carry money as a number: every JavaScript client would parse it
// into a float64 and reintroduce the error this type removes.
func TestMoneyMarshalsAsString(t *testing.T) {
	b, err := json.Marshal(struct {
		Amount Money `json:"amount"`
	}{Amount: 150050})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if string(b) != `{"amount":"1500.50"}` {
		t.Fatalf("got %s, want {\"amount\":\"1500.50\"}", b)
	}
}

func TestMoneyUnmarshalsFromStringAndNumber(t *testing.T) {
	var v struct {
		Amount Money `json:"amount"`
	}
	if err := json.Unmarshal([]byte(`{"amount":"1500.50"}`), &v); err != nil {
		t.Fatalf("string form: %v", err)
	}
	if v.Amount != 150050 {
		t.Fatalf("string form gave %d paise", v.Amount)
	}

	// A bare number is accepted for hand-written requests, but re-read from its
	// literal text rather than through float64.
	if err := json.Unmarshal([]byte(`{"amount":1500.50}`), &v); err != nil {
		t.Fatalf("number form: %v", err)
	}
	if v.Amount != 150050 {
		t.Fatalf("number form gave %d paise", v.Amount)
	}
}

func TestMoneyUnmarshalRejectsBadInput(t *testing.T) {
	var v struct {
		Amount Money `json:"amount"`
	}
	if err := json.Unmarshal([]byte(`{"amount":"10.005"}`), &v); err == nil {
		t.Fatal("expected excess precision to be rejected at the JSON boundary too")
	}
}
