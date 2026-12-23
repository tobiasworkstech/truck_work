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

// Each token has its own cookie, so both stay under the browser's limit.
func TestTokenCookies(t *testing.T) {
	c, _ := New("dev")
	now := time.Now()
	s := Session{AccessToken: strings.Repeat("x", 2400), SID: "sid", ExpiresAt: now.Add(-time.Second)}
	rt := Refresh{Token: strings.Repeat("y", 2000), SID: "sid", ExpiresAt: now.Add(30 * time.Minute)}
	rec := httptest.NewRecorder()
	if err := c.WriteTokens(rec, s, rt, false); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	for _, ck := range rec.Result().Cookies() {
		if len(ck.Value) >= 4096 || !ck.HttpOnly || ck.MaxAge < 29*60 {
			t.Errorf("%s: %d bytes, HttpOnly %v, MaxAge %d", ck.Name, len(ck.Value), ck.HttpOnly, ck.MaxAge)
		}
		req.AddCookie(ck)
	}
	got, err := c.ReadSession(req)
	if err != nil || got == nil || !got.Expired(now) {
		t.Fatalf("an expired session must still be readable: %v %v", got, err)
	}
	if r := c.ReadRefresh(req, *got); r == nil || r.Token != rt.Token {
		t.Fatal("refresh token not read back")
	}
	req.AddCookie(&http.Cookie{Name: "other", Value: "1"})
	StripCookies(req)
	if h := req.Header.Get("Cookie"); h != "other=1" {
		t.Errorf("forwarded cookies = %q", h)
	}
}

func TestOversizedCookieIsAnError(t *testing.T) {
	c, _ := New("dev")
	err := c.WriteSession(httptest.NewRecorder(),
		Session{AccessToken: strings.Repeat("x", 4000), ExpiresAt: time.Now().Add(time.Minute)}, false)
	if err == nil {
		t.Fatal("want an error instead of a cookie the browser drops")
	}
}
