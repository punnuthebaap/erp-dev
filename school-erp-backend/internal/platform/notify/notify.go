// Package notify is the outbound-message layer: one interface per channel, and
// a registry that walks a preference list until something accepts.
//
// The design point is that nothing here writes to the database. A caller has
// already persisted a notifications row before any provider is touched, so a
// crash between "provider accepted" and "row updated" retries a message rather
// than losing one — and a provider outage is a status on a row, not a support
// ticket to a WhatsApp reseller.
//
// R2 ships in_app and log for real, and stubs the paid channels. The stubs are
// not placeholders: returning ErrNotConfigured is what exercises the fallback
// path, so a school on a plan without WhatsApp silently degrades to push and
// in-app instead of failing.
package notify

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
)

// ErrNotConfigured means this channel has no credentials in this environment.
// It is a fallthrough signal, not a failure: the registry moves to the next
// channel and the message is never marked failed because of it.
var ErrNotConfigured = errors.New("channel not configured")

// ErrUnreachable means the channel is configured but this recipient cannot be
// reached on it — no phone number, no device token. Also a fallthrough.
var ErrUnreachable = errors.New("recipient unreachable on this channel")

const (
	ChannelInApp    = "in_app"
	ChannelPush     = "push"
	ChannelSMS      = "sms"
	ChannelWhatsApp = "whatsapp"
	ChannelEmail    = "email"
)

type Message struct {
	Kind    string
	Subject string
	Body    string
	Phone   string
	Email   string
	// Tokens is every device registered to the recipient. Push sends to all of
	// them: a parent with a phone and a tablet expects both to buzz.
	Tokens []string
	// HasUser is false for a guardian who has never logged in, which is most of
	// them in year one. in_app cannot serve those, so it declines.
	HasUser bool
}

type Provider interface {
	Channel() string
	Send(ctx context.Context, m Message) (ref string, err error)
}

type Registry struct {
	log       *slog.Logger
	providers map[string]Provider
}

func NewRegistry(log *slog.Logger, providers ...Provider) *Registry {
	r := &Registry{log: log, providers: make(map[string]Provider, len(providers))}
	for _, p := range providers {
		r.providers[p.Channel()] = p
	}
	return r
}

// Result records what actually happened, including the channels that declined.
// The declines matter: "your WhatsApp credits ran out" and "we never had this
// parent's number" look identical from the sent/failed status alone.
type Result struct {
	Channel  string
	Ref      string
	Declined []string
}

// Dispatch walks the preference list in order and returns on the first success.
//
// A channel that is missing, unconfigured or unreachable is recorded and
// skipped. A channel that is configured and genuinely errors also falls
// through — a WhatsApp timeout should still get an SMS out — but the error is
// returned alongside if nothing else succeeds.
func (r *Registry) Dispatch(ctx context.Context, channels []string, m Message) (Result, error) {
	res := Result{}
	var lastErr error

	for _, ch := range channels {
		p, ok := r.providers[ch]
		if !ok {
			res.Declined = append(res.Declined, ch+": no provider")
			continue
		}
		ref, err := p.Send(ctx, m)
		switch {
		case err == nil:
			res.Channel, res.Ref = ch, ref
			return res, nil
		case errors.Is(err, ErrNotConfigured), errors.Is(err, ErrUnreachable):
			res.Declined = append(res.Declined, ch+": "+err.Error())
		default:
			res.Declined = append(res.Declined, ch+": "+err.Error())
			lastErr = err
		}
	}

	if lastErr != nil {
		return res, fmt.Errorf("all channels failed, last error: %w", lastErr)
	}
	// Nothing errored — every channel simply declined. That is a skip, not a
	// failure, and retrying it would burn 25 attempts for nothing.
	return res, ErrUnreachable
}

// Declined renders the decline list for the last_error column.
func (r Result) DeclinedString() string { return strings.Join(r.Declined, "; ") }

// ─── providers ───────────────────────────────────────────────────────────────

// InApp is the always-available channel: the notifications row IS the delivery.
// It declines only when there is no login to show it to.
type InApp struct{}

func (InApp) Channel() string { return ChannelInApp }
func (InApp) Send(_ context.Context, m Message) (string, error) {
	if !m.HasUser {
		return "", ErrUnreachable
	}
	return "", nil
}

// Log stands in for a paid channel during demo and development. It is registered
// under whatever channel name it is constructed with, so a Stage-D demo can show
// the full WhatsApp path working without an account.
type Log struct {
	channel string
	log     *slog.Logger
}

func NewLog(channel string, log *slog.Logger) Log { return Log{channel: channel, log: log} }

func (l Log) Channel() string { return l.channel }

func (l Log) Send(_ context.Context, m Message) (string, error) {
	// Each channel has its own address, and they are not interchangeable. An
	// earlier version fell back through phone → email → tokens for every channel,
	// which "delivered" a push notification to a phone number: the fallback chain
	// then stopped at push and the parent with no app installed got nothing,
	// while the outbox recorded a successful send.
	to, err := l.addressFor(m)
	if err != nil {
		return "", err
	}
	l.log.Info("notification (log provider)",
		"channel", l.channel, "to", to, "kind", m.Kind, "subject", m.Subject, "body", m.Body)
	return "log:" + l.channel, nil
}

func (l Log) addressFor(m Message) (string, error) {
	switch l.channel {
	case ChannelPush:
		if len(m.Tokens) == 0 {
			return "", ErrUnreachable
		}
		return fmt.Sprintf("%d device(s)", len(m.Tokens)), nil
	case ChannelEmail:
		if m.Email == "" {
			return "", ErrUnreachable
		}
		return m.Email, nil
	default: // sms, whatsapp
		if m.Phone == "" {
			return "", ErrUnreachable
		}
		return m.Phone, nil
	}
}

// Unconfigured is registered for every paid channel with no credentials. It
// exists so the channel appears in the registry and declines explicitly, rather
// than being absent and reported as "no provider" — which reads like a bug.
type Unconfigured struct{ channel string }

func NewUnconfigured(channel string) Unconfigured { return Unconfigured{channel: channel} }

func (u Unconfigured) Channel() string { return u.channel }
func (u Unconfigured) Send(context.Context, Message) (string, error) {
	return "", ErrNotConfigured
}
