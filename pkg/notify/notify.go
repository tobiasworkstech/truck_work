// Package notify is the transport-agnostic interface for SMS / email
// / push delivery. notification-svc consumes platform events and
// builds Message values; a Provider is the only abstraction that
// knows how to actually send. The default impl writes to slog and
// never touches the network so dev runs stay self-contained — real
// Twilio / FCM / Postmark impls land alongside this without changing
// any consumer code.
package notify

import (
	"context"
	"fmt"
	"log/slog"
)

// Channel separates dispatch logic. Each Provider can serve any
// subset of channels; the Router below picks one based on the
// channel field of the inbound Message.
type Channel string

const (
	ChannelSMS   Channel = "sms"
	ChannelEmail Channel = "email"
	ChannelPush  Channel = "push"
)

// Message is what notification-svc hands a Provider. To is the
// channel-native address (E.164 phone, RFC 5322 email, FCM/APNs
// device token); when the calling service hasn't resolved it yet,
// callers MAY pass the user sub UUID — the Log impl tolerates that,
// real providers will reject.
type Message struct {
	Channel Channel
	To      string
	Subject string
	Body    string
	// UserSub is the originating user's JWT sub, kept only for log
	// attribution. Never forwarded to the channel-native provider.
	UserSub string
}

// Provider is the one method every transport implements. A returned
// error causes the consumer to Nak the underlying NATS message so
// JetStream retries; impls SHOULD distinguish 4xx (terminal) from
// 5xx (retriable) and return nil-with-side-effect for terminal
// failures so JetStream doesn't redeliver forever.
type Provider interface {
	Send(ctx context.Context, m Message) error
}

// Log is the dev-default provider — never makes a network call,
// just writes a structured log line so existing observability
// dashboards keep showing notifications. Production deployments
// should override per-channel via env-driven config.
type Log struct {
	log *slog.Logger
}

// NewLog returns a Provider that writes one slog INFO line per
// Send. Returns nil error always so consumer acks proceed normally.
func NewLog(log *slog.Logger) *Log {
	return &Log{log: log}
}

func (l *Log) Send(_ context.Context, m Message) error {
	l.log.Info("notify (log-only)",
		"channel", m.Channel,
		"to", m.To,
		"subject", m.Subject,
		"user_sub", m.UserSub,
	)
	return nil
}

// Router dispatches messages to a Provider by Channel. notification-
// svc holds one Router; main.go builds it with the appropriate
// concrete Providers (or the same Log instance for every channel in
// dev).
type Router struct {
	bySMS, byEmail, byPush Provider
}

// NewRouter requires every channel to have a provider so a config
// gap doesn't silently drop notifications. Pass the same Log for
// every slot in dev.
func NewRouter(sms, email, push Provider) *Router {
	return &Router{bySMS: sms, byEmail: email, byPush: push}
}

func (r *Router) Send(ctx context.Context, m Message) error {
	switch m.Channel {
	case ChannelSMS:
		return r.bySMS.Send(ctx, m)
	case ChannelEmail:
		return r.byEmail.Send(ctx, m)
	case ChannelPush:
		return r.byPush.Send(ctx, m)
	}
	return fmt.Errorf("notify: unknown channel %q", m.Channel)
}
