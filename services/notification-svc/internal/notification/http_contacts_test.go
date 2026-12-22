package notification

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func newContactsServer(t *testing.T, status int, body string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer s3cret" {
			t.Errorf("Authorization = %q, want internal bearer", got)
		}
		if !strings.HasPrefix(r.URL.Path, "/internal/contacts/") {
			t.Errorf("path = %s", r.URL.Path)
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
}

func TestHTTPContactsResolvesChannels(t *testing.T) {
	srv := newContactsServer(t, http.StatusOK, `{"sub":"x","email":"carol@acme.com","phone":"+15551112222"}`)
	defer srv.Close()
	c := NewHTTPContacts(srv.URL, "s3cret")

	email, err := c.EmailFor(context.Background(), "11111111-1111-1111-1111-111111111111")
	if err != nil || email != "carol@acme.com" {
		t.Errorf("EmailFor = %q, %v", email, err)
	}
	phone, err := c.PhoneFor(context.Background(), "11111111-1111-1111-1111-111111111111")
	if err != nil || phone != "+15551112222" {
		t.Errorf("PhoneFor = %q, %v", phone, err)
	}
}

// Missing contact, missing field, and push all error — the Processor
// logs and falls back to the user sub, so delivery degrades without
// failing the consumer.
func TestHTTPContactsErrors(t *testing.T) {
	notFound := newContactsServer(t, http.StatusNotFound, "not found")
	defer notFound.Close()
	c := NewHTTPContacts(notFound.URL, "s3cret")
	if _, err := c.EmailFor(context.Background(), "x"); err == nil {
		t.Error("EmailFor on 404 = nil error, want error")
	}

	noPhone := newContactsServer(t, http.StatusOK, `{"email":"only@email.here"}`)
	defer noPhone.Close()
	c2 := NewHTTPContacts(noPhone.URL, "s3cret")
	if _, err := c2.PhoneFor(context.Background(), "x"); err == nil {
		t.Error("PhoneFor with no phone on file = nil error, want error")
	}
	if _, err := c2.PushTokenFor(context.Background(), "x"); err == nil {
		t.Error("PushTokenFor = nil error, want not-implemented error")
	}
}
