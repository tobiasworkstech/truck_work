package session

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// Browsers silently drop a cookie whose value exceeds ~4096 bytes. A
// Keycloak access token is ~1.5 KB; the regression we're guarding against
// is the session cookie ballooning past the limit (e.g. by also stuffing
// the ID + refresh tokens in), which drops the cookie and breaks login.
func TestSessionCookieStaysUnderBrowserLimit(t *testing.T) {
	c, err := New("dev-only-please-override-in-prod")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	// A generously large access token (~2 KB) plus several roles — bigger
	// than a typical Keycloak token, so passing here means real ones fit.
	sess := Session{
		AccessToken: strings.Repeat("x", 2048),
		Subject:     "00000000-0000-0000-0000-000000000001",
		Name:        "Some Driver",
		Email:       "driver@example.com",
		Roles:       []string{"driver", "offline_access", "uma_authorization", "default-roles-truckwork"},
		ExpiresAt:   time.Now().Add(30 * time.Minute),
	}

	rec := httptest.NewRecorder()
	if err := c.WriteSession(rec, sess, false); err != nil {
		t.Fatalf("WriteSession: %v", err)
	}
	var cookie *http.Cookie
	for _, ck := range rec.Result().Cookies() {
		if ck.Name == SessionCookie {
			cookie = ck
		}
	}
	if cookie == nil {
		t.Fatal("no tw_session cookie was set")
	}
	const browserLimit = 4096
	if len(cookie.Value) >= browserLimit {
		t.Errorf("tw_session value is %d bytes, must stay under the %d browser cap", len(cookie.Value), browserLimit)
	}
}

func TestSessionRoundTrip(t *testing.T) {
	c, _ := New("dev")
	want := Session{
		AccessToken: "header.payload.sig",
		Subject:     "abc",
		Name:        "Ed",
		Email:       "ed@example.com",
		Roles:       []string{"driver"},
		ExpiresAt:   time.Now().Add(10 * time.Minute).Round(time.Second),
	}
	rec := httptest.NewRecorder()
	if err := c.WriteSession(rec, want, false); err != nil {
		t.Fatalf("WriteSession: %v", err)
	}
	ck := rec.Result().Cookies()[0]

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.AddCookie(ck)
	got, err := c.ReadSession(req)
	if err != nil {
		t.Fatalf("ReadSession: %v", err)
	}
	if got == nil {
		t.Fatal("ReadSession returned nil for a freshly written cookie")
	}
	if got.AccessToken != want.AccessToken || got.Subject != want.Subject ||
		got.Email != want.Email || len(got.Roles) != 1 || got.Roles[0] != "driver" {
		t.Errorf("round-trip mismatch: got %+v want %+v", got, want)
	}
}

// Absent cookie → (nil, nil), not an error.
func TestReadSessionAbsentCookie(t *testing.T) {
	c, _ := New("dev")
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	s, err := c.ReadSession(req)
	if err != nil || s != nil {
		t.Errorf("absent cookie = (%v, %v), want (nil, nil)", s, err)
	}
}
