package notify

import (
	"context"
	"fmt"
	"log/slog"
	"net/smtp"
	"strings"
)

// SMTP delivers email via a plain SMTP relay. Locally that's Mailpit
// (mailpit:1025 in compose — every message lands in its web inbox at
// :8025, nothing leaves the machine); in production point it at a real
// relay with Auth set.
type SMTP struct {
	addr string // host:port
	from string
	auth smtp.Auth // nil for unauthenticated relays (Mailpit)
	log  *slog.Logger
	// send is the seam for tests; defaults to smtp.SendMail.
	send func(addr string, a smtp.Auth, from string, to []string, msg []byte) error
}

func NewSMTP(addr, from string, auth smtp.Auth, log *slog.Logger) *SMTP {
	return &SMTP{addr: addr, from: from, auth: auth, log: log, send: smtp.SendMail}
}

// Send delivers one message. A recipient that isn't an email address is
// terminal — Contacts resolution fell back to a user sub — so it's
// logged and dropped rather than redelivered forever.
func (s *SMTP) Send(_ context.Context, m Message) error {
	if !strings.Contains(m.To, "@") {
		s.log.Warn("smtp: recipient is not an email address; dropping",
			"to", m.To, "user_sub", m.UserSub, "subject", m.Subject)
		return nil
	}
	msg := []byte("From: " + s.from + "\r\n" +
		"To: " + m.To + "\r\n" +
		"Subject: " + m.Subject + "\r\n" +
		"MIME-Version: 1.0\r\n" +
		"Content-Type: text/plain; charset=UTF-8\r\n" +
		"\r\n" +
		m.Body + "\r\n")
	if err := s.send(s.addr, s.auth, s.from, []string{m.To}, msg); err != nil {
		return fmt.Errorf("smtp send to %s: %w", m.To, err)
	}
	return nil
}
