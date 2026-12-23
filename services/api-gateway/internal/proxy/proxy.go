// Package proxy turns the gateway into a thin reverse proxy in front of
// the seven Go services. The route table mirrors the prefix shape used
// by the existing Vite dev proxy so the SPAs can opt into the gateway by
// flipping their `target` to it without code changes.
//
//	/api/dispatch/<rest>      → dispatch-svc/<rest>
//	/api/tickets/<rest>       → ticket-svc/<rest>
//	/api/tracking/<rest>      → tracking-svc/<rest>
//	/api/trucks/<rest>        → truck-svc/<rest>
//	/api/invoices/<rest>      → invoice-svc/<rest>
//	/api/payouts/<rest>       → payout-svc/<rest>
//	/api/notifications/<rest> → notification-svc/<rest>
//
// Each upstream gets a *single* ReverseProxy instance, reused per
// request, with a tuned http.Transport that keeps a connection pool to
// the docker bridge.
package proxy

import (
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"path"
	"strings"
	"time"
)

type Route struct {
	Prefix   string // path prefix on the gateway, with a trailing slash
	Upstream string // base URL of the backend service
	Label    string // for metrics + logs
}

type Router struct {
	routes []routeProxy
	log    *slog.Logger
}

type routeProxy struct {
	prefix   string
	label    string
	upstream *url.URL
	proxy    *httputil.ReverseProxy
}

func New(routes []Route, log *slog.Logger) (*Router, error) {
	r := &Router{log: log}
	for _, rt := range routes {
		u, err := url.Parse(rt.Upstream)
		if err != nil {
			return nil, fmt.Errorf("parse upstream %s: %w", rt.Upstream, err)
		}
		prefix := rt.Prefix
		if !strings.HasSuffix(prefix, "/") {
			prefix += "/"
		}
		rp := httputil.NewSingleHostReverseProxy(u)
		// httputil.NewSingleHostReverseProxy preserves Host by default;
		// override the Director so we (a) strip the gateway prefix and
		// (b) set the Host to the upstream so a backend that validates
		// Host: dispatch-svc (or anything else) doesn't see "localhost".
		base := rp.Director
		stripped := strings.TrimSuffix(prefix, "/") // e.g. "/api/dispatch"
		rp.Director = func(req *http.Request) {
			base(req)
			// Strip the gateway prefix and forward the remainder. If the
			// caller hit /api/dispatch with no trailing slash + no
			// resource, forward as "/" so the upstream sees its root.
			rest := strings.TrimPrefix(req.URL.Path, stripped)
			if rest == "" {
				rest = "/"
			}
			req.URL.Path = rest
			req.URL.RawPath = ""
			req.Host = u.Host
		}
		rp.Transport = newTransport()
		rp.ErrorHandler = func(w http.ResponseWriter, req *http.Request, err error) {
			log.ErrorContext(req.Context(), "upstream proxy error", "label", rt.Label, "path", req.URL.Path, "err", err)
			http.Error(w, "upstream unavailable", http.StatusBadGateway)
		}
		r.routes = append(r.routes, routeProxy{
			prefix:   prefix,
			label:    rt.Label,
			upstream: u,
			proxy:    rp,
		})
	}
	return r, nil
}

// ServeHTTP dispatches the request to the first matching route by
// prefix. The router itself is the http.Handler the gateway mux mounts
// at "/api/".
func (r *Router) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	// Routes under /internal/ are for calls between services (the bank's
	// webhooks among them), and /metrics for Prometheus: neither is
	// reachable from outside.
	if internalPath(req.URL.Path) {
		http.NotFound(w, req)
		return
	}
	for _, rp := range r.routes {
		if strings.HasPrefix(req.URL.Path, rp.prefix) || req.URL.Path == strings.TrimSuffix(rp.prefix, "/") {
			rp.proxy.ServeHTTP(w, req)
			return
		}
	}
	http.NotFound(w, req)
}

// internalPath reports whether the upstream path of /api/<service>/<rest>
// starts with internal, once cleaned, or is the service's metrics, which carry
// business numbers and are for Prometheus only.
func internalPath(p string) bool {
	parts := strings.SplitN(strings.TrimPrefix(path.Clean("/"+p), "/"), "/", 4)
	if len(parts) >= 3 && parts[0] == "api" && (parts[2] == "internal" ||
		(parts[2] == "metrics" && len(parts) == 3)) {
		return true
	}
	// The same check on the path as sent, which the upstream receives.
	raw := strings.SplitN(strings.TrimPrefix(p, "/"), "/", 3)
	if len(raw) != 3 {
		return false
	}
	rest := strings.TrimLeft(raw[2], "/")
	return rest == "metrics" || rest == "metrics/" || strings.HasPrefix(rest, "internal/")
}

// Labels returns the configured upstream labels — handy for /healthz
// and admin diagnostics.
func (r *Router) Labels() []string {
	out := make([]string, 0, len(r.routes))
	for _, rp := range r.routes {
		out = append(out, rp.label)
	}
	return out
}

func newTransport() *http.Transport {
	// Reasonable defaults for upstream-pool sizes; the gateway will be
	// the bottleneck before any of these fire under normal load.
	return &http.Transport{
		DialContext: (&net.Dialer{
			Timeout:   5 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          200,
		MaxIdleConnsPerHost:   50,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   5 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
	}
}
