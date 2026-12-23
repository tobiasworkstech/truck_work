// api-gateway is the single edge router for the Truck Work platform.
// It terminates the public connection, enforces request-shape limits,
// applies security headers + CORS + per-IP rate limit, runs the OIDC
// PKCE handshake on /oauth/*, optionally verifies a Keycloak bearer,
// and reverse-proxies /api/* to the seven internal Go services.
//
// What it does NOT do today:
//   - TLS termination (terminate at an ingress / reverse proxy in
//     production; plain HTTP here is fine because host ports bind
//     to 127.0.0.1).
//   - Outbound token introspection (verifier is JWKS-based).
package main

import (
	"context"
	"errors"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"

	"github.com/tobiasworkstech/truck_work/pkg/auth"
	"github.com/tobiasworkstech/truck_work/pkg/httpx"
	"github.com/tobiasworkstech/truck_work/pkg/log"
	"github.com/tobiasworkstech/truck_work/pkg/metrics"
	"github.com/tobiasworkstech/truck_work/pkg/tracing"

	"github.com/tobiasworkstech/truck_work/services/api-gateway/internal/config"
	gwoidc "github.com/tobiasworkstech/truck_work/services/api-gateway/internal/oidc"
	"github.com/tobiasworkstech/truck_work/services/api-gateway/internal/proxy"
	"github.com/tobiasworkstech/truck_work/services/api-gateway/internal/ratelimit"
	"github.com/tobiasworkstech/truck_work/services/api-gateway/internal/security"
	"github.com/tobiasworkstech/truck_work/services/api-gateway/internal/session"
)

func main() {
	logger := log.New("api-gateway")
	cfg := config.Load()

	// Fail closed: refuse to run unauthenticated unless explicitly opted in.
	if err := auth.CheckMode(cfg.AuthEnabled); err != nil {
		logger.Error("startup blocked", "err", err)
		os.Exit(1)
	}
	if err := auth.CheckDevLogin(cfg.AuthEnabled, cfg.DevLoginEnabled); err != nil {
		logger.Error("startup blocked", "err", err)
		os.Exit(1)
	}

	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	if cfg.ConfigPath != "" {
		logger.Info("config loaded", "path", cfg.ConfigPath)
	}

	traceShutdown, err := tracing.Init(ctx, "api-gateway")
	if err != nil {
		logger.Warn("tracing init", "err", err)
	}
	defer func() {
		stopCtx, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		_ = traceShutdown(stopCtx)
	}()

	mreg := metrics.New("api-gateway")

	// Session codec for cookie-based auth (PKCE handshake state +
	// post-login access-token cookie). The dev default key is short
	// so SHA-256 fills it out; production must override SESSION_KEY.
	sess, err := session.New(cfg.SessionKey)
	if err != nil {
		logger.Error("session codec init", "err", err)
		os.Exit(1)
	}
	// A predictable SESSION_KEY means forgeable session cookies. Tolerated
	// only in the insecure dev posture (auth off); with auth on, refuse to
	// boot rather than ship a deterministic cookie key.
	if cfg.SessionKey == "" || cfg.SessionKey == "dev-only-please-override-in-prod" {
		if cfg.AuthEnabled {
			logger.Error("refusing to start: SESSION_KEY is unset / dev default while auth is enabled — set a strong 32-byte SESSION_KEY")
			os.Exit(1)
		}
		logger.Warn("SESSION_KEY is unset / dev default — fine for insecure dev mode, MUST override in prod")
	}

	// OIDC handler (PKCE login/callback/logout/me). Mounted whenever an
	// OIDC issuer is configured — independent of AUTH_ENABLED — so the
	// browser login flow is available even in an auth-off dev stack
	// (enforcing auth on /api/* is a separate concern, gated below).
	// Discovery failure degrades to a warning; /oauth/* simply won't
	// mount. The prod misconfig hard-exit lives in the verifier block.
	var oidcH *gwoidc.Handler
	sessions := gwoidc.NewSessions(sess, logger)
	if cfg.OIDCIssuer != "" {
		build := func() error {
			h, err := gwoidc.New(ctx, cfg.OIDCIssuer, cfg.OIDCClient,
				cfg.OIDCClientSecret, cfg.OIDCRedirectURL, cfg.PostLoginRedirect, cfg.AllowedOrigins, sessions, logger)
			if err == nil {
				oidcH = h
			}
			return err
		}
		if cfg.AuthEnabled {
			if err := auth.Retry(ctx, auth.DiscoveryTimeout, build); err != nil {
				logger.Error("auth enabled but OIDC discovery failed", "issuer", cfg.OIDCIssuer, "err", err)
				os.Exit(1)
			}
		} else if err := build(); err != nil {
			logger.Warn("oidc init failed; /oauth/* will not mount", "err", err)
		}
	}

	// Auth — optional. When AUTH_ENABLED=false the verifier stays nil
	// and tokens pass through untouched. The gateway never strips or
	// rewrites the Authorization header; upstreams still validate the
	// JWT themselves with the same JWKS so a misconfigured gateway
	// can never accidentally authorize a request that an upstream
	// would otherwise reject.
	var verifier *auth.Verifier
	if cfg.AuthEnabled {
		v, err := auth.NewVerifierWithRetry(ctx, cfg.OIDCIssuer, cfg.OIDCClient, auth.DiscoveryTimeout)
		if err != nil {
			logger.Error("auth enabled but OIDC discovery failed", "issuer", cfg.OIDCIssuer, "err", err)
			os.Exit(1)
		}
		if cfg.DevLoginEnabled {
			v.EnableDevLogin()
		}
		verifier = v
		logger.Info("auth enabled", "issuer", cfg.OIDCIssuer, "dev_login", cfg.DevLoginEnabled)
	} else {
		logger.Warn("auth disabled — gateway passes tokens through without verification (dev only)")
	}

	// Build the reverse-proxy router.
	router, err := proxy.New([]proxy.Route{
		{Prefix: "/api/dispatch/", Upstream: cfg.DispatchURL, Label: "dispatch-svc"},
		{Prefix: "/api/tickets/", Upstream: cfg.TicketURL, Label: "ticket-svc"},
		{Prefix: "/api/tracking/", Upstream: cfg.TrackingURL, Label: "tracking-svc"},
		{Prefix: "/api/trucks/", Upstream: cfg.TruckURL, Label: "truck-svc"},
		{Prefix: "/api/invoices/", Upstream: cfg.InvoiceURL, Label: "invoice-svc"},
		{Prefix: "/api/payouts/", Upstream: cfg.PayoutURL, Label: "payout-svc"},
		{Prefix: "/api/notifications/", Upstream: cfg.NotificationURL, Label: "notification-svc"},
	}, logger)
	if err != nil {
		logger.Error("build proxy router", "err", err)
		os.Exit(1)
	}

	// Rate limiter + background sweeper.
	rl := ratelimit.New(cfg.RateLimitRPS, cfg.RateLimitBurst, ratelimit.ParseCIDRs(cfg.TrustedProxyCIDRs))
	stopSweep := make(chan struct{})
	go rl.SweepLoop(stopSweep)
	defer close(stopSweep)

	mux := http.NewServeMux()

	// Health + metrics stay unauthenticated so probes work and
	// Prometheus can scrape. They are NOT rate-limited.
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})
	mux.Handle("GET /metrics", mreg.Handler())

	// HSTS only when this listener actually terminates TLS — over plain
	// HTTP it would poison browsers against http://localhost.
	headersMW := security.Headers(httpx.TLSEnabled(cfg.TLSCertFile, cfg.TLSKeyFile))

	// /oauth/* — PKCE login, callback, logout, me. Runs the
	// browser-edge middlewares (headers, CORS, rate limit, metrics)
	// but NOT the session-cookie promotion (these handlers own the
	// cookie lifecycle) and NOT the upstream JWT verifier (login
	// requests are unauthenticated by design).
	if oidcH != nil {
		oauthMux := http.NewServeMux()
		oidcH.Register(oauthMux)
		var oauthHandler http.Handler = oauthMux
		oauthHandler = rl.Middleware(oauthHandler)
		oauthHandler = mreg.Middleware("/oauth")(oauthHandler)
		oauthHandler = security.CORS(cfg.AllowedOrigins)(oauthHandler)
		oauthHandler = headersMW(oauthHandler)
		mux.Handle("/oauth/", oauthHandler)
		logger.Info("oidc routes mounted", "redirect_url", cfg.OIDCRedirectURL)
	}

	// /api/* runs the full chain. Order from outermost to innermost:
	//   tracing → security headers → CORS → metrics → rate limit →
	//   body cap → session-cookie → auth → proxy.
	//
	// Session middleware promotes a tw_session cookie into an
	// Authorization: Bearer header BEFORE the auth verifier inspects
	// the request, so the same JWT-based middleware handles both
	// curl/mobile callers (header) and SPA callers (cookie).
	authMW := func(next http.Handler) http.Handler { return next }
	if verifier != nil {
		authMW = verifier.Middleware
	}

	apiHandler := authMW(router)
	apiHandler = security.MaxBytes(cfg.MaxRequestBytes)(apiHandler)
	apiHandler = gwoidc.SessionMiddleware(sessions,
		gwoidc.TrustedOrigins(cfg.AllowedOrigins, cfg.OIDCRedirectURL), logger)(apiHandler)
	apiHandler = rl.Middleware(apiHandler)
	apiHandler = mreg.Middleware("/api")(apiHandler)
	apiHandler = security.CORS(cfg.AllowedOrigins)(apiHandler)
	apiHandler = headersMW(apiHandler)

	mux.Handle("/api/", apiHandler)

	srv := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           tracing.WrapHandler(otelhttp.NewHandler(mux, "http.server")),
		ReadHeaderTimeout: cfg.ReadHeaderTimeout,
		ReadTimeout:       cfg.ReadTimeout,
		WriteTimeout:      cfg.WriteTimeout,
		IdleTimeout:       cfg.IdleTimeout,
	}

	go func() {
		scheme := "http"
		if httpx.TLSEnabled(cfg.TLSCertFile, cfg.TLSKeyFile) {
			scheme = "https"
		}
		logger.Info("listening", "addr", cfg.HTTPAddr, "scheme", scheme,
			"upstreams", router.Labels())
		if err := httpx.ListenAndServe(srv, cfg.TLSCertFile, cfg.TLSKeyFile); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("http server", "err", err)
			cancel()
		}
	}()

	<-ctx.Done()
	logger.Info("shutting down")
	shutdownCtx, c2 := context.WithTimeout(context.Background(), 10*time.Second)
	defer c2()
	_ = srv.Shutdown(shutdownCtx)
}
