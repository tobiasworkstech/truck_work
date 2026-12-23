// Package security holds the HTTP middlewares that defend the gateway:
// security headers, a request-body cap, and a per-IP token bucket.
package security

import (
	"net/http"

	"github.com/tobiasworkstech/truck_work/services/api-gateway/internal/origin"
)

// Headers attaches the baseline browser-protection set to every
// response. The gateway is the only place these need to live since
// everything an SPA pulls flows through here once the deployment moves
// off the Vite dev proxy.
//
// hsts must be true only when this listener terminates TLS — sending
// `Strict-Transport-Security` over plain HTTP would brick the dev
// workflow (browsers would refuse http://localhost for a year).
func Headers(hsts bool) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			h := w.Header()
			// MIME sniffing → off; the upstream services set Content-Type
			// explicitly already.
			h.Set("X-Content-Type-Options", "nosniff")
			// Embedding the SPA in an external <iframe> is never legitimate
			// for an operations console.
			h.Set("X-Frame-Options", "DENY")
			// Don't leak the previous URL to APIs we don't control.
			h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
			// Reject the cross-origin-resource-policy default of "cross-
			// origin" — the dev SPAs only load JSON from this origin.
			h.Set("Cross-Origin-Resource-Policy", "same-origin")
			// Conservative permissions policy. Adjust as features need.
			h.Set("Permissions-Policy", "geolocation=(self), camera=(self), microphone=()")
			if hsts {
				h.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
			}
			next.ServeHTTP(w, r)
		})
	}
}

// MaxBytes wraps r.Body in http.MaxBytesReader so a handler can't be
// forced to read more than `limit` bytes from a single request. Photo
// uploads on ticket-svc already cap at 20 MB internally; the default
// limit at the gateway is 25 MB to give it a tiny headroom while still
// rejecting outright abuse.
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

// CORS implements a tiny allow-list. Pass a comma-separated list of
// origins (e.g. "http://localhost:5173,http://localhost:5175"). Only
// an exact origin match gets CORS headers. An empty list disables
// CORS.
func CORS(allowedOrigins string) func(http.Handler) http.Handler {
	allow := origin.NewList(allowedOrigins)
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if len(allow) > 0 {
				h := w.Header()
				h.Add("Vary", "Origin")
				if o := r.Header.Get("Origin"); allow.Allows(o) {
					h.Set("Access-Control-Allow-Origin", o)
					h.Set("Access-Control-Allow-Credentials", "true")
					if r.Method == http.MethodOptions {
						h.Set("Access-Control-Allow-Methods", "GET,POST,PUT,PATCH,DELETE,OPTIONS")
						h.Set("Access-Control-Allow-Headers",
							"Authorization,Content-Type,Accept,X-Requested-With,Idempotency-Key")
						h.Set("Access-Control-Max-Age", "600")
						w.WriteHeader(http.StatusNoContent)
						return
					}
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}
