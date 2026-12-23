package oidc

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"golang.org/x/oauth2"

	gwsession "github.com/tobiasworkstech/truck_work/services/api-gateway/internal/session"
)

const (
	allowed     = "https://app.example.com,http://localhost:5173"
	redirectURL = "https://gw.example.com/oauth/callback"
)

var discard = slog.New(slog.NewTextHandler(io.Discard, nil))

func sessionCookie(t *testing.T, codec *gwsession.Codec) *http.Cookie {
	t.Helper()
	rec := httptest.NewRecorder()
	err := codec.WriteSession(rec, gwsession.Session{
		AccessToken: "token-from-cookie", ExpiresAt: time.Now().Add(time.Hour),
	}, false)
	if err != nil {
		t.Fatal(err)
	}
	return rec.Result().Cookies()[0]
}

func TestSessionMiddlewareCrossSite(t *testing.T) {
	codec, err := gwsession.New("test-key")
	if err != nil {
		t.Fatal(err)
	}
	var reached string
	h := SessionMiddleware(NewSessions(codec, discard), TrustedOrigins(allowed, redirectURL), discard)(
		http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			reached = "upstream " + r.Header.Get("Authorization")
		}))

	cases := []struct {
		name    string
		method  string
		headers map[string]string
		refused bool
	}{
		{"allowed origin", "POST", map[string]string{"Origin": "https://app.example.com"}, false},
		{"gateway's own origin", "POST", map[string]string{"Origin": "https://gw.example.com"}, false},
		{"foreign origin", "POST", map[string]string{"Origin": "https://evil.example"}, true},
		{"null origin", "POST", map[string]string{"Origin": "null"}, true},
		{"no origin or referer", "POST", nil, true},
		{"referer fallback", "PUT", map[string]string{"Referer": "https://app.example.com/a"}, false},
		{"foreign referer", "DELETE", map[string]string{"Referer": "https://evil.example/a"}, true},
		{"suffix look-alike", "POST", map[string]string{"Origin": "https://app.example.com.evil.example"}, true},
		{"prefix look-alike", "POST", map[string]string{"Origin": "https://myapp.example.com"}, true},
		{"different port", "PATCH", map[string]string{"Origin": "https://app.example.com:8443"}, true},
		{"different scheme", "POST", map[string]string{"Origin": "http://app.example.com"}, true},
		{"forwarded host is not trusted", "POST", map[string]string{
			"Origin": "https://evil.example", "X-Forwarded-Host": "evil.example", "X-Forwarded-Proto": "https",
		}, true},
		{"bearer bypass", "POST", map[string]string{"Origin": "https://evil.example", "Authorization": "Bearer own"}, false},
		{"safe GET", "GET", map[string]string{"Origin": "https://evil.example"}, false},
		{"safe HEAD", "HEAD", nil, false},
		{"safe OPTIONS", "OPTIONS", nil, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			reached = ""
			r := httptest.NewRequest(c.method, "/api/dispatch/jobs", nil)
			r.AddCookie(sessionCookie(t, codec))
			for k, v := range c.headers {
				r.Header.Set(k, v)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, r)
			if c.refused {
				if rec.Code != http.StatusForbidden || reached != "" {
					t.Fatalf("status %d, reached %q; want 403 before the upstream", rec.Code, reached)
				}
				return
			}
			if rec.Code != http.StatusOK || reached == "" {
				t.Fatalf("status %d, reached %q; want it passed on", rec.Code, reached)
			}
			want := "upstream Bearer token-from-cookie"
			if a := c.headers["Authorization"]; a != "" {
				want = "upstream " + a
			}
			if reached != want {
				t.Errorf("reached = %q, want %q", reached, want)
			}
		})
	}
}

func testHandler(t *testing.T) *Handler {
	t.Helper()
	var issuer *httptest.Server
	issuer = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(issuer.Close)
	codec, err := gwsession.New("test-key")
	if err != nil {
		t.Fatal(err)
	}
	return &Handler{
		Sessions:        NewSessions(codec, discard),
		EndSessionURL:   issuer.URL + "/logout",
		OAuth2:          &oauth2.Config{ClientID: "client"},
		Session:         codec,
		Log:             discard,
		DefaultReturnTo: "https://app.example.com",
		ReturnOrigins:   TrustedOrigins(allowed, ""),
		TrustedOrigins:  TrustedOrigins(allowed, redirectURL),
	}
}

func TestLogout(t *testing.T) {
	h := testHandler(t)
	mux := http.NewServeMux()
	h.Register(mux)
	call := func(method, origin, returnTo string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "/oauth/logout?return_to="+url.QueryEscape(returnTo), nil)
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, r)
		return rec
	}
	target := func(rec *httptest.ResponseRecorder) string {
		u, err := url.Parse(rec.Header().Get("Location"))
		if err != nil {
			t.Fatal(err)
		}
		return u.Query().Get("post_logout_redirect_uri")
	}

	ok := call("POST", "http://localhost:5173", "http://localhost:5173/")
	if ok.Code != http.StatusSeeOther || target(ok) != "http://localhost:5173/" {
		t.Errorf("allowed: %d to %q", ok.Code, target(ok))
	}
	if got := target(call("POST", "http://localhost:5173", "https://evil.example/")); got != h.DefaultReturnTo {
		t.Errorf("foreign return_to went to %q, want the default", got)
	}
	for _, origin := range []string{"", "null", "https://evil.example"} {
		rec := call("POST", origin, "")
		if rec.Code != http.StatusForbidden || len(rec.Result().Cookies()) != 0 {
			t.Errorf("origin %q: status %d, %d cookies; want 403 and none", origin, rec.Code, len(rec.Result().Cookies()))
		}
	}
	if rec := call("GET", "http://localhost:5173", ""); rec.Code != http.StatusMethodNotAllowed || len(rec.Result().Cookies()) != 0 {
		t.Errorf("GET logout: status %d, want 405 with no cookie change", rec.Code)
	}
}

func TestLoginStoresOnlyAcceptedReturnURL(t *testing.T) {
	h := testHandler(t)
	cases := map[string]string{
		"https://app.example.com/jobs?page=2": "https://app.example.com/jobs?page=2",
		"https://evil.example/":               "https://app.example.com",
		"//evil.example":                      "https://app.example.com",
		"":                                    "https://app.example.com",
	}
	for in, want := range cases {
		r := httptest.NewRequest("GET", "/oauth/login?return_to="+url.QueryEscape(in), nil)
		rec := httptest.NewRecorder()
		h.login(rec, r)
		next := httptest.NewRequest("GET", "/oauth/callback", nil)
		for _, c := range rec.Result().Cookies() {
			next.AddCookie(c)
		}
		p, err := h.Session.ReadPKCE(next)
		if err != nil || p == nil {
			t.Fatalf("%q: no PKCE cookie: %v", in, err)
		}
		if p.ReturnTo != want {
			t.Errorf("return_to %q stored as %q, want %q", in, p.ReturnTo, want)
		}
	}
}
