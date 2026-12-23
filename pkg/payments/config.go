package payments

import (
	"errors"
	"fmt"
	"net/url"
	"time"
)

// Providers selectable with PAYMENT_PROVIDER.
const (
	ProviderNone = "none"
	ProviderSim  = "sim"
)

// Config is the payment settings shared by invoice-svc and payout-svc.
type Config struct {
	Provider      string
	BankURL       string
	APIKey        string
	WebhookSecret string
	PollInterval  time.Duration
}

// ConfigFromEnv reads the settings. PAYMENT_PROVIDER defaults to none; sim
// refuses to start unless it is explicitly allowed.
func ConfigFromEnv(getenv func(string) string) (Config, error) {
	def := func(name, fallback string) string {
		if v := getenv(name); v != "" {
			return v
		}
		return fallback
	}
	c := Config{Provider: def("PAYMENT_PROVIDER", ProviderNone)}
	switch c.Provider {
	case ProviderNone:
		return c, nil
	case ProviderSim:
	default:
		return Config{}, fmt.Errorf("PAYMENT_PROVIDER must be %q or %q", ProviderNone, ProviderSim)
	}
	switch getenv("INSECURE_ALLOW_SIM_BANK") {
	case "1", "true", "TRUE", "True", "yes":
	default:
		return Config{}, errors.New("PAYMENT_PROVIDER=sim uses a SIMULATED bank and INSECURE_ALLOW_SIM_BANK is not set — refusing to start. Set PAYMENT_PROVIDER=none, or INSECURE_ALLOW_SIM_BANK=true for local testing")
	}
	c.BankURL = def("BANK_URL", "http://127.0.0.1:8099")
	c.APIKey = getenv("BANK_API_KEY")
	c.WebhookSecret = getenv("BANK_WEBHOOK_SECRET")
	if c.APIKey == "" || c.WebhookSecret == "" {
		return Config{}, errors.New("BANK_API_KEY and BANK_WEBHOOK_SECRET are required with PAYMENT_PROVIDER=sim")
	}
	if u, err := url.Parse(c.BankURL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return Config{}, errors.New("BANK_URL must be an http(s) URL")
	}
	d, err := time.ParseDuration(def("PAYMENT_POLL_INTERVAL", "30s"))
	if err != nil || d <= 0 {
		return Config{}, errors.New("PAYMENT_POLL_INTERVAL must be a positive duration")
	}
	c.PollInterval = d
	return c, nil
}

// NewProvider returns the configured provider, nil for none.
func (c Config) NewProvider() Provider {
	if c.Provider != ProviderSim {
		return nil
	}
	return NewSimClient(c.BankURL, c.APIKey)
}
