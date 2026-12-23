package config

import (
	"os"

	"github.com/tobiasworkstech/truck_work/pkg/config"
)

type Config struct {
	ConfigPath      string `yaml:"-"`
	PostgresDSN     string `yaml:"postgres_dsn" env:"POSTGRES_DSN"`
	NATSURL         string `yaml:"nats_url" env:"NATS_URL"`
	HTTPAddr        string `yaml:"http_addr" env:"HTTP_ADDR"`
	AuthEnabled     bool   `yaml:"auth_enabled" env:"AUTH_ENABLED"`
	DevLoginEnabled bool
	OIDCIssuer      string `yaml:"oidc_issuer" env:"OIDC_ISSUER"`
	OIDCClient      string `yaml:"oidc_client" env:"OIDC_CLIENT"`
	// The zone statement dates are read in.
	SettlementTimezone string
	// Object storage for receipt photos.
	MinIOEndpoint  string
	MinIOAccessKey string
	MinIOSecretKey string
	MinIOBucket    string
	MinIOUseSSL    bool
	MinIORegion    string
}

func Load() Config {
	f, _ := config.Load("")
	return Config{
		HTTPAddr:        envOr("HTTP_ADDR", ":8086"),
		PostgresDSN:     envOr("POSTGRES_DSN", "postgres://truckwork:truckwork@localhost:5432/truckwork?sslmode=disable"),
		NATSURL:         envOr("NATS_URL", "nats://localhost:4222"),
		AuthEnabled:     boolEnvOr("AUTH_ENABLED", f.Auth.Enabled),
		DevLoginEnabled: boolEnvOr("DEV_LOGIN_ENABLED", f.Auth.DevLogin.Enabled),
		OIDCIssuer:      envOr("OIDC_ISSUER", f.Auth.OIDC.Issuer),
		OIDCClient:      envOr("OIDC_CLIENT_ID", f.Auth.OIDC.ClientID),
		ConfigPath:      f.Path,

		SettlementTimezone: envOr("SETTLEMENT_TIMEZONE", "UTC"),
		MinIOEndpoint:      envOr("MINIO_ENDPOINT", "localhost:9000"),
		MinIOAccessKey:     envOr("MINIO_ACCESS_KEY", "minioadmin"),
		MinIOSecretKey:     envOr("MINIO_SECRET_KEY", "minioadmin"),
		MinIOBucket:        envOr("MINIO_BUCKET", "tickets"),
		MinIOUseSSL:        os.Getenv("MINIO_USE_SSL") == "true",
		MinIORegion:        envOr("MINIO_REGION", "us-east-1"),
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
