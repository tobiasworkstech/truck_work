package config

import (
	"os"
)

type Config struct {
	NATSURL     string `yaml:"nats_url"     env:"NATS_URL"`
	PostgresDSN string `yaml:"postgres_dsn" env:"POSTGRES_DSN"`
	HTTPAddr    string `yaml:"http_addr"    env:"HTTP_ADDR"`

	// Per-channel provider config. Each channel falls back to the Log
	// provider when its envs are unset, so a bare local run stays
	// self-contained. Base URLs are seams: tests and local stacks point
	// them at fakes so nothing leaves the machine.
	SMTPAddr string // e.g. mailpit:1025 — enables the email provider
	SMTPFrom string

	TwilioBaseURL    string
	TwilioAccountSID string // enables the SMS provider (with auth token)
	TwilioAuthToken  string
	TwilioFrom       string

	FCMBaseURL   string
	FCMServerKey string // enables the push provider

	// Contacts resolution: dispatch-svc's internal endpoint. Both must
	// be set or recipient resolution falls back to user subs.
	ContactsURL      string
	InternalAPIToken string

	// StaffEmail receives notices that need a person (a returned payment).
	StaffEmail string
}

func Load() Config {
	return Config{
		HTTPAddr:    envOr("HTTP_ADDR", ":8087"),
		NATSURL:     envOr("NATS_URL", "nats://localhost:4222"),
		PostgresDSN: envOr("POSTGRES_DSN", "postgres://truckwork:truckwork@localhost:5432/truckwork?sslmode=disable"),

		SMTPAddr: envOr("SMTP_ADDR", ""),
		SMTPFrom: envOr("SMTP_FROM", "no-reply@truckwork.local"),

		TwilioBaseURL:    envOr("TWILIO_BASE_URL", "https://api.twilio.com"),
		TwilioAccountSID: envOr("TWILIO_ACCOUNT_SID", ""),
		TwilioAuthToken:  envOr("TWILIO_AUTH_TOKEN", ""),
		TwilioFrom:       envOr("TWILIO_FROM", ""),

		FCMBaseURL:   envOr("FCM_BASE_URL", "https://fcm.googleapis.com"),
		FCMServerKey: envOr("FCM_SERVER_KEY", ""),

		ContactsURL:      envOr("CONTACTS_URL", ""),
		InternalAPIToken: envOr("INTERNAL_API_TOKEN", ""),
		StaffEmail:       envOr("STAFF_EMAIL", "billing@truckwork.local"),
	}
}

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}
