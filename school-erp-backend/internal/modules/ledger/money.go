package ledger

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// Money is an exact amount in paise — the minor unit — never rupees as a float.
//
// float64 cannot represent 0.1, so ₹0.10 + ₹0.20 is not ₹0.30, and a ledger that
// is off by a paisa is a ledger the school stops trusting. An int64 of paise is
// exact by construction and needs no library.
//
// It crosses the database boundary as text (numeric(14,2) cast to ::text) rather
// than as a driver-decoded float, and the JSON boundary as a string, because
// JavaScript numbers are float64 and would reintroduce the same error in the
// browser after all the care taken here.
//
// int64 paise reaches ±₹92,233,720,368,547.75, which is beyond any school.
type Money int64

// Rupee is one rupee in paise.
const Rupee Money = 100

var (
	ErrMoneyFormat = errors.New("amount must look like 1234.56")
	ErrMoneyRange  = errors.New("amount is out of range")
)

// ParseMoney reads an exact decimal amount. It accepts "1500", "1500.5" and
// "1500.50"; it rejects anything with more than two decimal places rather than
// rounding, because silently turning ₹10.005 into ₹10.01 is how a total stops
// matching the sum of its lines.
func ParseMoney(s string) (Money, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, ErrMoneyFormat
	}

	neg := false
	switch s[0] {
	case '-':
		neg, s = true, s[1:]
	case '+':
		s = s[1:]
	}
	if s == "" {
		return 0, ErrMoneyFormat
	}

	whole, frac, hasFrac := strings.Cut(s, ".")
	if whole == "" && !hasFrac {
		return 0, ErrMoneyFormat
	}
	// ".50" is a plausible typo for "0.50" but also for "50"; refuse it.
	if whole == "" {
		return 0, ErrMoneyFormat
	}
	if !allDigits(whole) {
		return 0, ErrMoneyFormat
	}

	var paise int64
	switch {
	case !hasFrac:
		frac = "00"
	case len(frac) == 1 && allDigits(frac):
		frac += "0"
	case len(frac) == 2 && allDigits(frac):
		// exact
	default:
		return 0, ErrMoneyFormat
	}

	rupees, err := strconv.ParseInt(whole, 10, 64)
	if err != nil {
		return 0, ErrMoneyRange
	}
	f, err := strconv.ParseInt(frac, 10, 64)
	if err != nil {
		return 0, ErrMoneyFormat
	}

	// Overflow check before multiplying, not after — after is undefined.
	const maxRupees = (1<<63 - 1) / 100
	if rupees > maxRupees {
		return 0, ErrMoneyRange
	}
	paise = rupees*100 + f
	if neg {
		paise = -paise
	}
	return Money(paise), nil
}

func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// String renders the amount with exactly two decimal places, which is both what
// Postgres expects for a numeric(14,2) literal and what a receipt should show.
func (m Money) String() string {
	sign := ""
	v := int64(m)
	if v < 0 {
		sign, v = "-", -v
	}
	return fmt.Sprintf("%s%d.%02d", sign, v/100, v%100)
}

// IsZero, IsPositive and IsNegative exist so call sites read as intent rather
// than as arithmetic against a magic 0.
func (m Money) IsZero() bool     { return m == 0 }
func (m Money) IsPositive() bool { return m > 0 }
func (m Money) IsNegative() bool { return m < 0 }

func (m Money) Abs() Money {
	if m < 0 {
		return -m
	}
	return m
}

// MarshalJSON emits a string. A JSON number would be parsed by every JavaScript
// client as a float64, undoing the exactness this type exists to provide.
func (m Money) MarshalJSON() ([]byte, error) {
	return json.Marshal(m.String())
}

// UnmarshalJSON accepts a string, and also a JSON number so a hand-written curl
// or an older client is not silently rejected — the number is re-read from its
// literal text, not through float64.
func (m *Money) UnmarshalJSON(b []byte) error {
	s := strings.TrimSpace(string(b))
	if s == "null" {
		*m = 0
		return nil
	}
	if len(s) >= 2 && s[0] == '"' {
		var str string
		if err := json.Unmarshal(b, &str); err != nil {
			return err
		}
		parsed, err := ParseMoney(str)
		if err != nil {
			return err
		}
		*m = parsed
		return nil
	}
	parsed, err := ParseMoney(s)
	if err != nil {
		return err
	}
	*m = parsed
	return nil
}
