package security

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func runHeaders(t *testing.T, hsts bool) http.Header {
	t.Helper()
	h := Headers(hsts)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/x", nil))
	return rec.Header()
}

func TestHeadersBaselineAlwaysSet(t *testing.T) {
	got := runHeaders(t, false)
	want := map[string]string{
		"X-Content-Type-Options":       "nosniff",
		"X-Frame-Options":              "DENY",
		"Referrer-Policy":              "strict-origin-when-cross-origin",
		"Cross-Origin-Resource-Policy": "same-origin",
	}
	for k, v := range want {
		if got.Get(k) != v {
			t.Errorf("%s = %q, want %q", k, got.Get(k), v)
		}
	}
}

// HSTS must follow the TLS listener exactly: present when terminating
// TLS, absent on plain HTTP (it would poison browsers against
// http://localhost for a year).
func TestHeadersHSTSOnlyWithTLS(t *testing.T) {
	if got := runHeaders(t, false).Get("Strict-Transport-Security"); got != "" {
		t.Errorf("HSTS over plain HTTP = %q, want unset", got)
	}
	if got := runHeaders(t, true).Get("Strict-Transport-Security"); got != "max-age=31536000; includeSubDomains" {
		t.Errorf("HSTS with TLS = %q, want max-age=31536000; includeSubDomains", got)
	}
}

func TestCORSExactOriginsOnly(t *testing.T) {
	h := CORS("https://app.example.com/, *")(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	for origin, allowed := range map[string]bool{
		"https://app.example.com":              true,
		"https://evil.example":                 false,
		"https://app.example.com.evil.example": false,
		"http://app.example.com":               false,
		"null":                                 false,
		"*":                                    false,
	} {
		r := httptest.NewRequest(http.MethodOptions, "/api/x", nil)
		r.Header.Set("Origin", origin)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		want := ""
		if allowed {
			want = origin
		}
		if got := rec.Header().Get("Access-Control-Allow-Origin"); got != want {
			t.Errorf("Allow-Origin for %q = %q, want %q", origin, got, want)
		}
		if !allowed && rec.Header().Get("Access-Control-Allow-Credentials") != "" {
			t.Errorf("credentials allowed for %q", origin)
		}
	}
}
