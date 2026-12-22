// Package config loads gateway runtime settings from env vars.
//
// Every field has a working default so `go run ./cmd/api-gateway` against
// the local docker-compose stack just works. In production overrides will
// come from the deployment manifest.
package config

import (
	"os"
	"strconv"
	"time"

	"github.com/tobiasworkstech/truck_work/pkg/config"
)

type Config struct {
	HTTPAddr string

	// Upstream service URLs. Each is bound to a path prefix in
	// internal/proxy.Routes(). Defaults match the docker-compose
	// service names + internal ports.
	DispatchURL     string
	TicketURL       string
	TrackingURL     string
	TruckURL        string
	InvoiceURL      string
	PayoutURL       string
	NotificationURL string

	// Auth — read from the shared config.yml just like the upstream
	// services do, with env overrides.
	AuthEnabled      bool
	DevLoginEnabled  bool
	OIDCIssuer       string
	OIDCClient       string
	OIDCClientSecret string // only set for confidential Keycloak clients
	OIDCRedirectURL  string // absolute /oauth/callback URL the SPAs hit
	// Where /oauth/login lands when the caller gives no return_to. The
	// gateway serves no app at "/", so a bare "/" would 404 — point this
	// at a real SPA (the customer web app by default).
	PostLoginRedirect string
	SessionKey        string // 32-byte secret for AES-GCM cookie crypto

	// Request shaping
	MaxRequestBytes   int64         // total body cap, applied via http.MaxBytesReader
	ReadHeaderTimeout time.Duration // header read deadline
	ReadTimeout       time.Duration // full request read deadline
	WriteTimeout      time.Duration // total response write deadline
	IdleTimeout       time.Duration // keep-alive idle timeout

	// Rate limiting — token bucket per remote IP.
	RateLimitRPS   float64 // sustained requests per second per IP
	RateLimitBurst int     // burst capacity per IP
	// Comma-separated proxy CIDRs whose X-Forwarded-For is trusted. Empty
	// (default) = ignore XFF and key off the immediate peer, so a direct
	// client can't spoof the header to bypass the limit.
	TrustedProxyCIDRs string

	// CORS allow-list (comma-separated origins). Empty disables CORS.
	AllowedOrigins string

	// Ingress TLS termination. When both are set the gateway serves HTTPS
	// (TLS 1.2 floor); otherwise plain HTTP. Terminate TLS here at the
	// single edge — internal service hops stay HTTP on the bridge network.
	TLSCertFile string
	TLSKeyFile  string

	ConfigPath string
}

func Load() Config {
	cfgFile, _ := config.Load("")

	c := Config{
		HTTPAddr:        envStr("HTTP_ADDR", ":8090"),
		DispatchURL:     envStr("DISPATCH_URL", "http://dispatch-svc:8081"),
		TicketURL:       envStr("TICKET_URL", "http://ticket-svc:8082"),
		TrackingURL:     envStr("TRACKING_URL", "http://tracking-svc:8083"),
		TruckURL:        envStr("TRUCK_URL", "http://truck-svc:8084"),
		InvoiceURL:      envStr("INVOICE_URL", "http://invoice-svc:8085"),
		PayoutURL:       envStr("PAYOUT_URL", "http://payout-svc:8086"),
		NotificationURL: envStr("NOTIFICATION_URL", "http://notification-svc:8087"),

		AuthEnabled:       cfgFile.Auth.Enabled,
		DevLoginEnabled:   cfgFile.Auth.DevLogin.Enabled,
		OIDCIssuer:        cfgFile.Auth.OIDC.Issuer,
		OIDCClient:        cfgFile.Auth.OIDC.ClientID,
		OIDCClientSecret:  envStr("OIDC_CLIENT_SECRET", ""),
		OIDCRedirectURL:   envStr("OIDC_REDIRECT_URL", "http://localhost:8090/oauth/callback"),
		PostLoginRedirect: envStr("POST_LOGIN_REDIRECT", "http://localhost:5175"),
		SessionKey:        envStr("SESSION_KEY", "dev-only-please-override-in-prod"),

		MaxRequestBytes:   envInt64("MAX_REQUEST_BYTES", 25*1024*1024), // 25 MB
		ReadHeaderTimeout: envDuration("READ_HEADER_TIMEOUT", 5*time.Second),
		ReadTimeout:       envDuration("READ_TIMEOUT", 60*time.Second),
		WriteTimeout:      envDuration("WRITE_TIMEOUT", 60*time.Second),
		IdleTimeout:       envDuration("IDLE_TIMEOUT", 120*time.Second),

		RateLimitRPS:      envFloat("RATE_LIMIT_RPS", 50),
		RateLimitBurst:    int(envInt64("RATE_LIMIT_BURST", 100)),
		TrustedProxyCIDRs: envStr("TRUSTED_PROXY_CIDRS", ""),

		AllowedOrigins: envStr("ALLOWED_ORIGINS", "http://localhost:5173,http://localhost:5175"),

		TLSCertFile: envStr("TLS_CERT_FILE", ""),
		TLSKeyFile:  envStr("TLS_KEY_FILE", ""),

		ConfigPath: cfgFile.Path,
	}

	// Env always wins over YAML for auth.
	if v := os.Getenv("AUTH_ENABLED"); v != "" {
		c.AuthEnabled = parseBool(v)
	}
	if v := os.Getenv("DEV_LOGIN_ENABLED"); v != "" {
		c.DevLoginEnabled = parseBool(v)
	}
	if v := os.Getenv("OIDC_ISSUER"); v != "" {
		c.OIDCIssuer = v
	}
	if v := os.Getenv("OIDC_CLIENT_ID"); v != "" {
		c.OIDCClient = v
	}
	return c
}

func envStr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func envInt64(k string, def int64) int64 {
	if v := os.Getenv(k); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil {
			return n
		}
	}
	return def
}

func envFloat(k string, def float64) float64 {
	if v := os.Getenv(k); v != "" {
		if f, err := strconv.ParseFloat(v, 64); err == nil {
			return f
		}
	}
	return def
}

func envDuration(k string, def time.Duration) time.Duration {
	if v := os.Getenv(k); v != "" {
		if d, err := time.ParseDuration(v); err == nil {
			return d
		}
	}
	return def
}

func parseBool(v string) bool {
	switch v {
	case "true", "TRUE", "True", "1", "yes", "YES", "Yes":
		return true
	}
	return false
}
