// Package invite delivers onboarding credentials to a new user. The
// temp password is a one-time secret, so it is sent **directly** over
// SMTP from dispatch-svc — never written to the outbox or published on
// NATS, where it would be persisted and replayable. When no mailer is
// wired the on-screen InviteBanner in the admin SPA remains the
// delivery channel (the Onboard response still carries the invite).
package invite

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	"github.com/tobiasworkstech/truck_work/pkg/notify"
)

// Details is the credential bundle to relay. Role is "driver" or
// "customer" — used only for the email copy.
type Details struct {
	To           string
	Username     string
	TempPassword string
	LoginURL     string
	Role         string
}

// Sender is what the onboarding Services depend on. A nil Sender means
// "no email channel configured" and onboarding skips delivery.
type Sender interface {
	Send(ctx context.Context, d Details) error
}

// Mailer sends invites through any notify.Provider (SMTP in practice).
// Best-effort by contract: Onboard ignores the returned error because
// the account already exists and the admin still sees the invite
// on-screen — so Send logs its own failures here rather than bubbling
// a non-fatal email blip up into a 500.
type Mailer struct {
	prov notify.Provider
	from string
	log  *slog.Logger
}

func NewMailer(prov notify.Provider, from string, log *slog.Logger) *Mailer {
	return &Mailer{prov: prov, from: from, log: log}
}

func (m *Mailer) Send(ctx context.Context, d Details) error {
	role := d.Role
	if role == "" {
		role = "account"
	}
	subject := fmt.Sprintf("Your Truck Work %s account", role)
	var b strings.Builder
	fmt.Fprintf(&b, "Welcome to Truck Work.\n\n")
	fmt.Fprintf(&b, "An operator has created your %s sign-in.\n\n", role)
	fmt.Fprintf(&b, "Username: %s\n", d.Username)
	fmt.Fprintf(&b, "Temporary password: %s\n", d.TempPassword)
	if d.LoginURL != "" {
		fmt.Fprintf(&b, "Sign in: %s\n", d.LoginURL)
	}
	fmt.Fprintf(&b, "\nYou'll be asked to set a new password on first sign-in.\n")

	msg := notify.Message{Channel: notify.ChannelEmail, To: d.To, Subject: subject, Body: b.String()}
	if err := m.prov.Send(ctx, msg); err != nil {
		m.log.ErrorContext(ctx, "invite email send failed; on-screen invite is the fallback",
			"to", d.To, "role", role, "err", err)
		return err
	}
	m.log.InfoContext(ctx, "invite email sent", "to", d.To, "role", role)
	return nil
}
