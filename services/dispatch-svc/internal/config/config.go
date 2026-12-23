package config

import (
	"os"
	"strconv"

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

	// Keycloak Admin API — used for operator-driven onboarding. When
	// KeycloakAdminURL is set AND auth is enabled, /drivers/onboard and
	// /customers/onboard provision a real login; otherwise they fall back
	// to a DB-only record (dev behavior).
	KeycloakAdminURL      string
	KeycloakRealm         string
	KeycloakAdminUser     string
	KeycloakAdminPassword string
	// Scoped service account (prod): when the secret is set, the Keycloak
	// client uses client_credentials with a manage-users service account
	// instead of the master admin superuser.
	KeycloakSAClientID     string
	KeycloakSAClientSecret string
	LoginURL               string // shown in the invite so the user knows where to sign in
	// Static bearer for service-to-service calls (notification-svc →
	// GET /internal/contacts/{sub}). Empty disables the endpoint.
	InternalAPIToken string
	// SMTP for onboarding invite emails (temp password sent directly,
	// never via the event bus). Empty → invite shown on-screen only.
	SMTPAddr string
	SMTPFrom string

	// How long a job offer stands (Go duration, 0 = no expiry). Kept as
	// text so main can refuse to start on a typo.
	OfferTTL string

	// Waiting time: minutes on site before it counts, and the hourly rates
	// it suggests charging. A negative value marks text that did not parse.
	DetentionFreeMinutes     int
	DetentionRateCents       int
	DetentionDriverRateCents int

	// How often due order schedules are looked for (Go duration).
	ScheduleInterval string

	// Job messages older than this are deleted; 0 keeps them.
	MessageRetentionDays int

	// Object storage for incident photos.
	MinIOEndpoint  string
	MinIOAccessKey string
	MinIOSecretKey string
	MinIOBucket    string
	MinIOUseSSL    bool
	MinIORegion    string

	ConfigPath string // resolved config.yml path, "" if defaults
}

func Load() Config {
	f, _ := config.Load("")
	return Config{
		HTTPAddr:        envOr("HTTP_ADDR", ":8081"),
		PostgresDSN:     envOr("POSTGRES_DSN", "postgres://truckwork:truckwork@localhost:5432/truckwork?sslmode=disable"),
		NATSURL:         envOr("NATS_URL", "nats://localhost:4222"),
		AuthEnabled:     boolEnvOr("AUTH_ENABLED", f.Auth.Enabled),
		DevLoginEnabled: boolEnvOr("DEV_LOGIN_ENABLED", f.Auth.DevLogin.Enabled),
		OIDCIssuer:      envOr("OIDC_ISSUER", f.Auth.OIDC.Issuer),
		OIDCClient:      envOr("OIDC_CLIENT_ID", f.Auth.OIDC.ClientID),

		// Empty by default so a bare `make run-dispatch` (no Keycloak) keeps
		// onboarding DB-only and never tries to reach an absent Keycloak.
		// Set it (compose does) to provision real logins.
		KeycloakAdminURL:       envOr("KEYCLOAK_ADMIN_URL", ""),
		KeycloakRealm:          envOr("KEYCLOAK_REALM", "truckwork"),
		KeycloakAdminUser:      envOr("KEYCLOAK_ADMIN", "admin"),
		KeycloakAdminPassword:  envOr("KEYCLOAK_ADMIN_PASSWORD", "admin"),
		KeycloakSAClientID:     envOr("KEYCLOAK_SA_CLIENT_ID", ""),
		KeycloakSAClientSecret: envOr("KEYCLOAK_SA_CLIENT_SECRET", ""),
		LoginURL:               envOr("LOGIN_URL", "http://localhost:8090/oauth/login"),
		InternalAPIToken:       envOr("INTERNAL_API_TOKEN", ""),
		SMTPAddr:               envOr("SMTP_ADDR", ""),
		SMTPFrom:               envOr("SMTP_FROM", "no-reply@truckwork.local"),

		OfferTTL: envOr("OFFER_TTL", "15m"),

		DetentionFreeMinutes:     intEnvOr("DETENTION_FREE_MINUTES", 30),
		DetentionRateCents:       intEnvOr("DETENTION_RATE_CENTS_PER_HOUR", 0),
		DetentionDriverRateCents: intEnvOr("DETENTION_DRIVER_RATE_CENTS_PER_HOUR", 0),

		ScheduleInterval: envOr("ORDER_SCHEDULE_INTERVAL", "1m"),

		MessageRetentionDays: intEnvOr("MESSAGE_RETENTION_DAYS", 90),

		MinIOEndpoint:  envOr("MINIO_ENDPOINT", "localhost:9000"),
		MinIOAccessKey: envOr("MINIO_ACCESS_KEY", "minioadmin"),
		MinIOSecretKey: envOr("MINIO_SECRET_KEY", "minioadmin"),
		MinIOBucket:    envOr("MINIO_BUCKET", "tickets"),
		MinIOUseSSL:    os.Getenv("MINIO_USE_SSL") == "true",
		MinIORegion:    envOr("MINIO_REGION", "us-east-1"),

		ConfigPath: f.Path,
	}
}

func intEnvOr(k string, def int) int {
	v := os.Getenv(k)
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return -1
	}
	return n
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
