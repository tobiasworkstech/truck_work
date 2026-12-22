package auth

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func fastRetry(t *testing.T) {
	first, max := retryFirstDelay, retryMaxDelay
	retryFirstDelay, retryMaxDelay = time.Millisecond, 5*time.Millisecond
	t.Cleanup(func() { retryFirstDelay, retryMaxDelay = first, max })
}

// discoveryServer fails the first `failures` requests, then serves a valid
// discovery document.
func discoveryServer(t *testing.T, failures int32) (*httptest.Server, *atomic.Int32) {
	var calls atomic.Int32
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) <= failures {
			http.Error(w, "starting", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{
			"issuer":                 srv.URL,
			"authorization_endpoint": srv.URL + "/auth",
			"token_endpoint":         srv.URL + "/token",
			"jwks_uri":               srv.URL + "/certs",
		})
	}))
	t.Cleanup(srv.Close)
	return srv, &calls
}

func TestDiscoveryRetry(t *testing.T) {
	fastRetry(t)

	t.Run("succeeds after some failures", func(t *testing.T) {
		srv, calls := discoveryServer(t, 3)
		v, err := NewVerifierWithRetry(context.Background(), srv.URL, "api", 5*time.Second)
		if err != nil || v == nil {
			t.Fatalf("got %v, %v", v, err)
		}
		if calls.Load() != 4 {
			t.Errorf("calls = %d, want 4", calls.Load())
		}
	})

	t.Run("gives up at the limit", func(t *testing.T) {
		srv, calls := discoveryServer(t, 1<<30)
		if _, err := NewVerifierWithRetry(context.Background(), srv.URL, "api", 50*time.Millisecond); err == nil {
			t.Fatal("want an error")
		}
		if calls.Load() < 2 {
			t.Errorf("calls = %d, want more than one attempt", calls.Load())
		}
	})

	t.Run("stops on cancel", func(t *testing.T) {
		srv, _ := discoveryServer(t, 1<<30)
		ctx, cancel := context.WithCancel(context.Background())
		time.AfterFunc(20*time.Millisecond, cancel)
		start := time.Now()
		_, err := NewVerifierWithRetry(ctx, srv.URL, "api", time.Minute)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
		if time.Since(start) > 5*time.Second {
			t.Error("did not stop promptly")
		}
	})
}
