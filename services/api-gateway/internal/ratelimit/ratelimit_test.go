package ratelimit

import (
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
)

func newL(rps float64, burst int) *Limiter { return New(rps, burst, nil) }

func TestAllowExhaustsBurstThenRefuses(t *testing.T) {
	// rps very low so the bucket does not refill during the test; burst
	// is the only budget. The first `burst` calls succeed, the next must
	// be refused.
	l := newL(0.0001, 3)
	for i := 0; i < 3; i++ {
		if !l.Allow("1.2.3.4") {
			t.Fatalf("call %d within burst was refused", i+1)
		}
	}
	if l.Allow("1.2.3.4") {
		t.Fatal("call beyond burst was allowed, want refused")
	}
}

func TestAllowIsPerKey(t *testing.T) {
	l := newL(0.0001, 1)
	if !l.Allow("a") {
		t.Fatal("first call for key a refused")
	}
	// Different key has its own fresh bucket.
	if !l.Allow("b") {
		t.Fatal("first call for key b refused — buckets are not per-key")
	}
	if l.Allow("a") {
		t.Fatal("second call for key a allowed — budget leaked")
	}
}

func TestMiddlewareReturns429WithRetryAfter(t *testing.T) {
	l := newL(0.0001, 1)
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	h := l.Middleware(next)

	req := func() *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.RemoteAddr = "9.9.9.9:5555"
		h.ServeHTTP(rec, r)
		return rec
	}

	if rec := req(); rec.Code != http.StatusOK {
		t.Fatalf("first request = %d, want 200", rec.Code)
	}
	rec := req()
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("second request = %d, want 429", rec.Code)
	}
	if rec.Header().Get("Retry-After") == "" {
		t.Error("429 response missing Retry-After header")
	}
}

func mkReq(remoteAddr, xff string) *http.Request {
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.RemoteAddr = remoteAddr
	if xff != "" {
		r.Header.Set("X-Forwarded-For", xff)
	}
	return r
}

// Default (no trusted proxies): X-Forwarded-For is IGNORED. This is the
// fix for the spoofing bypass — a direct client that sets XFF must still
// be keyed by its real peer address, not the forged header.
func TestClientIPIgnoresXFFWhenNoTrustedProxies(t *testing.T) {
	l := newL(1, 1) // no trusted CIDRs
	cases := []struct{ name, remoteAddr, xff, want string }{
		{"plain remote addr", "10.0.0.5:1234", "", "10.0.0.5"},
		{"spoofed XFF ignored", "10.0.0.5:1234", "1.2.3.4", "10.0.0.5"},
		{"spoofed XFF list ignored", "10.0.0.5:1234", "1.2.3.4, 5.6.7.8", "10.0.0.5"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := l.clientIP(mkReq(tc.remoteAddr, tc.xff)); got != tc.want {
				t.Errorf("clientIP = %q, want %q (XFF must be ignored)", got, tc.want)
			}
		})
	}
}

// Spoofing attempt: an attacker rotating X-Forwarded-For per request must
// NOT get a fresh bucket each time — all requests key to the same peer.
func TestSpoofedXFFCannotMintFreshBuckets(t *testing.T) {
	l := newL(0.0001, 1)
	r1 := mkReq("9.9.9.9:1", "111.111.111.111")
	r2 := mkReq("9.9.9.9:1", "222.222.222.222")
	if !l.Allow(l.clientIP(r1)) {
		t.Fatal("first request refused")
	}
	if l.Allow(l.clientIP(r2)) {
		t.Fatal("a rotated X-Forwarded-For got a fresh bucket — spoofing bypass not fixed")
	}
}

// When the immediate peer IS a trusted proxy, honor XFF — and walk it
// right-to-left so client-prepended forgeries (on the left) are skipped.
func TestClientIPHonorsXFFFromTrustedProxy(t *testing.T) {
	_, proxyNet, _ := net.ParseCIDR("10.0.0.0/8")
	l := New(1, 1, []*net.IPNet{proxyNet})
	cases := []struct{ name, remoteAddr, xff, want string }{
		{"single real client", "10.0.0.5:1234", "203.0.113.7", "203.0.113.7"},
		{"client forged a left entry", "10.0.0.5:1234", "6.6.6.6, 203.0.113.7", "203.0.113.7"},
		{"skip trailing trusted hop", "10.0.0.5:1234", "203.0.113.7, 10.0.0.9", "203.0.113.7"},
		{"untrusted peer ignores XFF", "8.8.8.8:1234", "203.0.113.7", "8.8.8.8"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := l.clientIP(mkReq(tc.remoteAddr, tc.xff)); got != tc.want {
				t.Errorf("clientIP = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestParseCIDRs(t *testing.T) {
	got := ParseCIDRs("10.0.0.0/8, , garbage, 172.16.0.0/12")
	if len(got) != 2 {
		t.Fatalf("ParseCIDRs returned %d nets, want 2 (blanks/invalid skipped)", len(got))
	}
}
