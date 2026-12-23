package oidc

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	gwsession "github.com/tobiasworkstech/truck_work/services/api-gateway/internal/session"
)

// fakeKeycloak hands out numbered tokens.
type fakeKeycloak struct {
	calls    atomic.Int32
	mu       sync.Mutex
	err      error
	delay    time.Duration
	lifetime time.Duration
}

func (k *fakeKeycloak) refresh(_ context.Context, token string) (tokenSet, error) {
	n := k.calls.Add(1)
	k.mu.Lock()
	err, delay, life := k.err, k.delay, k.lifetime
	k.mu.Unlock()
	time.Sleep(delay)
	if err != nil {
		return tokenSet{}, err
	}
	if life == 0 {
		life = 5 * time.Minute
	}
	now := time.Now()
	return tokenSet{
		access: fmt.Sprintf("access-%d", n), refresh: fmt.Sprintf("refresh-%d", n),
		issued: now, expires: now.Add(life), refreshExpires: now.Add(30 * time.Minute),
	}, nil
}

type rig struct {
	t     *testing.T
	codec *gwsession.Codec
	m     *Sessions
	kc    *fakeKeycloak
	h     http.Handler
}

func newRig(t *testing.T) *rig {
	t.Helper()
	codec, err := gwsession.New("test-key")
	if err != nil {
		t.Fatal(err)
	}
	kc := &fakeKeycloak{}
	m := NewSessions(codec, discard)
	m.refresh = kc.refresh
	h := SessionMiddleware(m, TrustedOrigins(allowed, redirectURL), discard)(
		http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = fmt.Fprintf(w, "%s|%s", r.Header.Get("Authorization"), r.Header.Get("Cookie"))
		}))
	return &rig{t: t, codec: codec, m: m, kc: kc, h: h}
}

// cookies of a session whose access token has `left` of a 5 minute lifetime.
func (g *rig) cookies(left time.Duration) []*http.Cookie {
	g.t.Helper()
	rec := httptest.NewRecorder()
	now := time.Now()
	err := g.codec.WriteTokens(rec, gwsession.Session{
		AccessToken: "access-0", SID: "sid-1", ExpiresAt: now.Add(left), IssuedAt: now.Add(left - 5*time.Minute),
	}, gwsession.Refresh{Token: "refresh-0", SID: "sid-1", ExpiresAt: now.Add(30 * time.Minute)}, false)
	if err != nil {
		g.t.Fatal(err)
	}
	return rec.Result().Cookies()
}

func (g *rig) call(method string, cookies []*http.Cookie, headers ...string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "/api/dispatch/jobs", nil)
	for _, c := range cookies {
		r.AddCookie(c)
	}
	for i := 0; i+1 < len(headers); i += 2 {
		r.Header.Set(headers[i], headers[i+1])
	}
	rec := httptest.NewRecorder()
	g.h.ServeHTTP(rec, r)
	return rec
}

func cleared(rec *httptest.ResponseRecorder) bool {
	n := 0
	for _, c := range rec.Result().Cookies() {
		if c.MaxAge < 0 {
			n++
		}
	}
	return n == 2
}

func TestRefreshWhenDue(t *testing.T) {
	for _, c := range []struct {
		name  string
		left  time.Duration
		want  string
		calls int32
	}{
		{"fresh", 4 * time.Minute, "Bearer access-0|", 0},
		{"about to expire", 30 * time.Second, "Bearer access-1|", 1},
		{"expired", -time.Minute, "Bearer access-1|", 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			g := newRig(t)
			rec := g.call("GET", g.cookies(c.left))
			// The body also shows that no gateway cookie went upstream.
			if rec.Code != 200 || rec.Body.String() != c.want {
				t.Fatalf("%d %q, want %q", rec.Code, rec.Body.String(), c.want)
			}
			if got := g.kc.calls.Load(); got != c.calls {
				t.Errorf("calls = %d, want %d", got, c.calls)
			}
			if set := len(rec.Result().Cookies()); (c.calls > 0) != (set == 2) {
				t.Errorf("%d cookies set", set)
			}
		})
	}
}

func TestParallelAndLateRequestsRefreshOnce(t *testing.T) {
	g := newRig(t)
	g.kc.delay = 50 * time.Millisecond
	old := g.cookies(-time.Second)
	var wg sync.WaitGroup
	for range 40 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if rec := g.call("GET", old); rec.Body.String() != "Bearer access-1|" {
				t.Errorf("%d %q", rec.Code, rec.Body.String())
			}
		}()
	}
	wg.Wait()
	// One sent before the new cookie arrived.
	if rec := g.call("GET", old); rec.Body.String() != "Bearer access-1|" {
		t.Errorf("late request: %q", rec.Body.String())
	}
	if got := g.kc.calls.Load(); got != 1 {
		t.Fatalf("calls = %d, want 1", got)
	}
}

func TestKeptResultThatExpiredIsFollowed(t *testing.T) {
	g := newRig(t)
	g.kc.lifetime = time.Millisecond
	old := g.cookies(-time.Second)
	g.call("GET", old)
	time.Sleep(5 * time.Millisecond)
	g.kc.mu.Lock()
	g.kc.lifetime = time.Hour
	g.kc.mu.Unlock()
	before := g.kc.calls.Load()
	rec := g.call("GET", old)
	if want := fmt.Sprintf("Bearer access-%d|", before+1); rec.Body.String() != want {
		t.Fatalf("%q, want %q", rec.Body.String(), want)
	}
}

func TestRefusedRefreshEndsSession(t *testing.T) {
	for _, left := range []time.Duration{30 * time.Second, -time.Minute} {
		g := newRig(t)
		g.kc.err = errRefused
		rec := g.call("GET", g.cookies(left))
		if rec.Code != 401 || !cleared(rec) {
			t.Errorf("left %v: %d, cleared %v", left, rec.Code, cleared(rec))
		}
	}
}

func TestOutage(t *testing.T) {
	g := newRig(t)
	g.kc.err = errors.New("connection refused")

	rec := g.call("GET", g.cookies(30*time.Second))
	if rec.Code != 200 || rec.Body.String() != "Bearer access-0|" || len(rec.Result().Cookies()) != 0 {
		t.Errorf("valid token: %d %q, %d cookies", rec.Code, rec.Body.String(), len(rec.Result().Cookies()))
	}
	rec = g.call("GET", g.cookies(-time.Minute))
	if rec.Code != 503 || len(rec.Result().Cookies()) != 0 {
		t.Errorf("expired token: %d, %d cookies; want 503 and the cookies kept", rec.Code, len(rec.Result().Cookies()))
	}
}

func TestSlowKeycloakDoesNotBlockAValidToken(t *testing.T) {
	if testing.Short() {
		t.Skip("waits")
	}
	g := newRig(t)
	g.kc.delay = validWait + time.Second
	rec := g.call("GET", g.cookies(30*time.Second))
	if rec.Body.String() != "Bearer access-0|" {
		t.Errorf("%q", rec.Body.String())
	}
}

func TestCrossSiteRequestRefreshesNothing(t *testing.T) {
	g := newRig(t)
	rec := g.call("POST", g.cookies(-time.Minute), "Origin", "https://evil.example")
	if rec.Code != 403 || g.kc.calls.Load() != 0 || len(rec.Result().Cookies()) != 0 {
		t.Errorf("%d, %d calls, %d cookies", rec.Code, g.kc.calls.Load(), len(rec.Result().Cookies()))
	}
}

func TestSignedOutSessionCannotReturn(t *testing.T) {
	g := newRig(t)
	old := g.cookies(4 * time.Minute)
	g.m.end("sid-1")
	if rec := g.call("GET", old); rec.Code != 401 || !cleared(rec) {
		t.Errorf("after sign-out: %d", rec.Code)
	}
	g.m.started("sid-1")
	if rec := g.call("GET", old); rec.Code != 200 {
		t.Errorf("after signing in again: %d", rec.Code)
	}
}

// Cookies written before refresh existed: no refresh token, no session id.
func TestSessionFromBeforeRefresh(t *testing.T) {
	g := newRig(t)
	legacy := func(left time.Duration) []*http.Cookie {
		rec := httptest.NewRecorder()
		if err := g.codec.WriteSession(rec, gwsession.Session{AccessToken: "old", ExpiresAt: time.Now().Add(left)}, false); err != nil {
			t.Fatal(err)
		}
		return rec.Result().Cookies()
	}
	if rec := g.call("GET", legacy(30*time.Second)); rec.Body.String() != "Bearer old|" {
		t.Errorf("valid: %d %q", rec.Code, rec.Body.String())
	}
	if rec := g.call("GET", legacy(-time.Second)); rec.Code != 401 || !cleared(rec) {
		t.Errorf("expired: %d", rec.Code)
	}
	if g.kc.calls.Load() != 0 {
		t.Error("nothing to refresh with")
	}
}

func TestRefreshCookieOfAnotherSessionIsIgnored(t *testing.T) {
	g := newRig(t)
	rec := httptest.NewRecorder()
	now := time.Now()
	_ = g.codec.WriteTokens(rec, gwsession.Session{AccessToken: "a", SID: "one", ExpiresAt: now.Add(-time.Second)},
		gwsession.Refresh{Token: "r", SID: "two", ExpiresAt: now.Add(time.Hour)}, false)
	if got := g.call("GET", rec.Result().Cookies()); got.Code != 401 || g.kc.calls.Load() != 0 {
		t.Errorf("%d, %d calls", got.Code, g.kc.calls.Load())
	}
}

func TestSessionIDFromToken(t *testing.T) {
	payload := base64.RawURLEncoding.EncodeToString([]byte(`{"sid":"abc"}`))
	if got := sessionID(strings.Join([]string{"h", payload, "s"}, ".")); got != "abc" {
		t.Errorf("sid = %q", got)
	}
	if got := sessionID("opaque"); got != "" {
		t.Errorf("sid = %q", got)
	}
}
