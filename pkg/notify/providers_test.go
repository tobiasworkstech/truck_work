package notify

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/smtp"
	"net/url"
	"strings"
	"testing"
)

func discard() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

// --- Twilio ----------------------------------------------------------

func TestTwilioSendsFormWithBasicAuth(t *testing.T) {
	var got url.Values
	var user, pass string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, pass, _ = r.BasicAuth()
		if r.URL.Path != "/2010-04-01/Accounts/AC123/Messages.json" {
			t.Errorf("path = %s", r.URL.Path)
		}
		body, _ := io.ReadAll(r.Body)
		got, _ = url.ParseQuery(string(body))
		w.WriteHeader(http.StatusCreated)
	}))
	defer srv.Close()

	p := NewTwilio(srv.URL, "AC123", "tok", "+15550001111", discard())
	err := p.Send(context.Background(), Message{Channel: ChannelSMS, To: "+15552223333", Body: "payout processed"})
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	if user != "AC123" || pass != "tok" {
		t.Errorf("basic auth = %s:%s", user, pass)
	}
	if got.Get("To") != "+15552223333" || got.Get("From") != "+15550001111" || got.Get("Body") != "payout processed" {
		t.Errorf("form = %v", got)
	}
}

// Status semantics: 4xx is terminal (nil — never redelivered), 5xx is
// retriable (error — consumer Naks).
func TestTwilioStatusSemantics(t *testing.T) {
	for _, tc := range []struct {
		status  int
		wantErr bool
	}{
		{http.StatusCreated, false},
		{http.StatusBadRequest, false},   // terminal: dropped, not retried
		{http.StatusUnauthorized, false}, // terminal: bad creds won't heal via retry
		{http.StatusInternalServerError, true},
		{http.StatusServiceUnavailable, true},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(tc.status)
		}))
		p := NewTwilio(srv.URL, "AC123", "tok", "+15550001111", discard())
		err := p.Send(context.Background(), Message{To: "+15552223333"})
		if (err != nil) != tc.wantErr {
			t.Errorf("status %d: err = %v, wantErr %v", tc.status, err, tc.wantErr)
		}
		srv.Close()
	}
}

// --- FCM -------------------------------------------------------------

func TestFCMSendsNotificationWithServerKey(t *testing.T) {
	var auth string
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("Authorization")
		if r.URL.Path != "/fcm/send" {
			t.Errorf("path = %s", r.URL.Path)
		}
		_ = json.NewDecoder(r.Body).Decode(&got)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	p := NewFCM(srv.URL, "srvkey", discard())
	err := p.Send(context.Background(), Message{Channel: ChannelPush, To: "device-token", Subject: "Job created", Body: "Pickup: A → B"})
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	if auth != "key=srvkey" {
		t.Errorf("Authorization = %q", auth)
	}
	if got["to"] != "device-token" {
		t.Errorf("to = %v", got["to"])
	}
	n, _ := got["notification"].(map[string]any)
	if n["title"] != "Job created" || n["body"] != "Pickup: A → B" {
		t.Errorf("notification = %v", n)
	}
}

func TestFCMStatusSemantics(t *testing.T) {
	for _, tc := range []struct {
		status  int
		wantErr bool
	}{
		{http.StatusOK, false},
		{http.StatusNotFound, false}, // terminal (bad device token)
		{http.StatusBadGateway, true},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(tc.status)
		}))
		p := NewFCM(srv.URL, "k", discard())
		err := p.Send(context.Background(), Message{To: "tok"})
		if (err != nil) != tc.wantErr {
			t.Errorf("status %d: err = %v, wantErr %v", tc.status, err, tc.wantErr)
		}
		srv.Close()
	}
}

// --- SMTP ------------------------------------------------------------

func TestSMTPBuildsRFC822Message(t *testing.T) {
	var gotAddr, gotFrom string
	var gotTo []string
	var gotMsg []byte
	p := NewSMTP("relay:1025", "no-reply@truckwork.local", nil, discard())
	p.send = func(addr string, _ smtp.Auth, from string, to []string, msg []byte) error {
		gotAddr, gotFrom, gotTo, gotMsg = addr, from, to, msg
		return nil
	}

	err := p.Send(context.Background(), Message{
		Channel: ChannelEmail, To: "carol@acme.com",
		Subject: "New invoice generated", Body: "Invoice X for $899.00 is ready.",
	})
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	if gotAddr != "relay:1025" || gotFrom != "no-reply@truckwork.local" {
		t.Errorf("addr/from = %s / %s", gotAddr, gotFrom)
	}
	if len(gotTo) != 1 || gotTo[0] != "carol@acme.com" {
		t.Errorf("to = %v", gotTo)
	}
	msg := string(gotMsg)
	for _, want := range []string{
		"From: no-reply@truckwork.local\r\n",
		"To: carol@acme.com\r\n",
		"Subject: New invoice generated\r\n",
		"\r\n\r\nInvoice X for $899.00 is ready.",
	} {
		if !strings.Contains(msg, want) {
			t.Errorf("message missing %q in:\n%s", want, msg)
		}
	}
}

// A non-email recipient means Contacts fell back to the user sub —
// terminal: dropped without calling the relay, never an error (which
// would redeliver forever).
func TestSMTPDropsNonEmailRecipient(t *testing.T) {
	p := NewSMTP("relay:1025", "no-reply@truckwork.local", nil, discard())
	called := false
	p.send = func(string, smtp.Auth, string, []string, []byte) error {
		called = true
		return nil
	}
	if err := p.Send(context.Background(), Message{To: "11111111-1111-1111-1111-111111111111"}); err != nil {
		t.Fatalf("Send: %v", err)
	}
	if called {
		t.Error("relay was called for a non-email recipient")
	}
}

func TestSMTPPropagatesRelayError(t *testing.T) {
	boom := errors.New("connection refused")
	p := NewSMTP("relay:1025", "no-reply@truckwork.local", nil, discard())
	p.send = func(string, smtp.Auth, string, []string, []byte) error { return boom }
	if err := p.Send(context.Background(), Message{To: "a@b.c"}); !errors.Is(err, boom) {
		t.Fatalf("err = %v, want %v", err, boom)
	}
}
