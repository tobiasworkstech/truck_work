package config

import (
	"os"

	"github.com/tobiasworkstech/truck_work/pkg/config"
)

type Config struct {
	HTTPAddr    string
	PostgresDSN string
	NATSURL     string

	AuthEnabled     bool
	DevLoginEnabled bool
	OIDCIssuer      string
	OIDCClient      string

	// OSRMBaseURL is the routing service for arrival estimates; empty (the
	// default) estimates from the straight-line distance.
	OSRMBaseURL string

	ConfigPath string
}

func Load() Config {
	f, _ := config.Load("")
	return Config{
		HTTPAddr:        envOr("HTTP_ADDR", ":8083"),
		PostgresDSN:     envOr("POSTGRES_DSN", "postgres://truckwork:truckwork@localhost:5432/truckwork?sslmode=disable"),
		NATSURL:         envOr("NATS_URL", "nats://localhost:4222"),
		AuthEnabled:     boolEnvOr("AUTH_ENABLED", f.Auth.Enabled),
		DevLoginEnabled: boolEnvOr("DEV_LOGIN_ENABLED", f.Auth.DevLogin.Enabled),
		OIDCIssuer:      envOr("OIDC_ISSUER", f.Auth.OIDC.Issuer),
		OIDCClient:      envOr("OIDC_CLIENT_ID", f.Auth.OIDC.ClientID),
		OSRMBaseURL:     os.Getenv("OSRM_BASE_URL"),
		ConfigPath:      f.Path,
	}
}

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func boolEnvOr(k string, def bool) bool {
	switch os.Getenv(k) {
	case "":
		return def
	case "1", "true", "TRUE", "True", "yes":
		return true
	default:
		return false
	}
}
