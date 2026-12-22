// Package httpx is the shared HTTP-server hardening glue. Every Go
// service used to ship an http.Server with only ReadHeaderTimeout set,
// leaving slow-body / write-stall / idle-keepalive attacks unbounded.
// NewServer and MaxBytes give every service a single source of truth
// for the timeouts and body cap that the api-gateway already enforces
// at the edge — belt-and-suspenders for the case where someone
// bypasses the gateway and talks to a service port directly.
package httpx

import (
	"crypto/tls"
	"net/http"
	"time"
)

const (
	DefaultReadHeaderTimeout = 5 * time.Second
	DefaultReadTimeout       = 60 * time.Second
	DefaultWriteTimeout      = 60 * time.Second
	DefaultIdleTimeout       = 120 * time.Second
	DefaultMaxRequestBytes   = 25 * 1024 * 1024 // 25 MB — matches api-gateway
)

// NewServer returns an *http.Server with every timeout populated.
// Mirrors the api-gateway defaults so a service hit directly on its
// port has the same shape it would see through the gateway.
func NewServer(addr string, handler http.Handler) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: DefaultReadHeaderTimeout,
		ReadTimeout:       DefaultReadTimeout,
		WriteTimeout:      DefaultWriteTimeout,
		IdleTimeout:       DefaultIdleTimeout,
	}
}

// HardenedTLSConfig is the baseline for any server terminating TLS:
// a TLS 1.2 floor (1.3 is negotiated when both ends support it). Go's
// default cipher selection at 1.2+ is already safe, so we only pin the
// minimum version.
func HardenedTLSConfig() *tls.Config {
	return &tls.Config{MinVersion: tls.VersionTLS12}
}

// ListenAndServe starts srv, terminating TLS (HTTPS) when both certFile
// and keyFile are set and serving plain HTTP otherwise. Used at the
// ingress (api-gateway) so the edge can speak HTTPS in front of the
// HTTP-internal services. Returns http.ErrServerClosed on graceful
// shutdown, exactly like the stdlib ListenAndServe* methods.
func ListenAndServe(srv *http.Server, certFile, keyFile string) error {
	if certFile != "" && keyFile != "" {
		if srv.TLSConfig == nil {
			srv.TLSConfig = HardenedTLSConfig()
		}
		return srv.ListenAndServeTLS(certFile, keyFile)
	}
	return srv.ListenAndServe()
}

// TLSEnabled reports whether both a cert and key path are configured.
func TLSEnabled(certFile, keyFile string) bool {
	return certFile != "" && keyFile != ""
}

// MaxBytes caps r.Body at `limit` bytes via http.MaxBytesReader so a
// handler can never be forced to read more than the supplied bound
// from a single request. Same shape as
// api-gateway/internal/security.MaxBytes — the two stay in sync.
func MaxBytes(limit int64) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Body != nil {
				r.Body = http.MaxBytesReader(w, r.Body, limit)
			}
			next.ServeHTTP(w, r)
		})
	}
}
