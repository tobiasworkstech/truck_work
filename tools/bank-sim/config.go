package main

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	Addr         string
	APIKey       string
	SimControls  bool
	SnapshotPath string
	Seed         uint64
	Options      Options
}

// loadConfig reads the environment. Any bad value is a startup error.
func loadConfig(getenv func(string) string) (Config, error) {
	var errs []error
	str := func(name, def string) string {
		if v := getenv(name); v != "" {
			return v
		}
		return def
	}
	fail := func(name, want string) { errs = append(errs, fmt.Errorf("%s must be %s", name, want)) }
	boolean := func(name string) bool {
		v, err := strconv.ParseBool(str(name, "false"))
		if err != nil {
			fail(name, "true or false")
		}
		return v
	}
	duration := func(name string, def time.Duration) time.Duration {
		v, err := time.ParseDuration(str(name, def.String()))
		if err != nil || v < 0 {
			fail(name, "a non-negative duration")
		}
		return v
	}
	rate := func(name string) float64 {
		v, err := strconv.ParseFloat(str(name, "0"), 64)
		if err != nil || !(v >= 0 && v <= 1) {
			fail(name, "a number from 0 to 1")
		}
		return v
	}
	integer := func(name string, def, lo, hi int64) int64 {
		v, err := strconv.ParseInt(str(name, strconv.FormatInt(def, 10)), 10, 64)
		if err != nil || v < lo || v > hi {
			fail(name, fmt.Sprintf("an integer from %d to %d", lo, hi))
		}
		return v
	}

	c := Config{
		Addr:         str("BANK_ADDR", "127.0.0.1:8099"),
		APIKey:       getenv("BANK_API_KEY"),
		SimControls:  boolean("BANK_SIM_CONTROLS"),
		SnapshotPath: getenv("BANK_SNAPSHOT_PATH"),
		Seed:         uint64(integer("BANK_SEED", 1, 0, 1<<62)),
		Options: Options{
			SettleDelay:    duration("BANK_SETTLE_DELAY", 2*time.Second),
			ReturnDelay:    duration("BANK_RETURN_DELAY", 5*time.Second),
			FailureRate:    rate("BANK_FAILURE_RATE"),
			ReturnRate:     rate("BANK_RETURN_RATE"),
			OverdraftLimit: integer("BANK_OVERDRAFT_LIMIT_CENTS", 0, 0, MaxCents),
			FeeCents:       integer("BANK_FEE_CENTS", 0, 0, MaxCents),
			FeeBPS:         integer("BANK_FEE_BPS", 0, 0, 10_000),
			Webhooks: WebhookOptions{
				Secret:        getenv("BANK_WEBHOOK_SECRET"),
				MaxAttempts:   int(integer("BANK_WEBHOOK_MAX_ATTEMPTS", 8, 1, 100)),
				Backoff:       duration("BANK_WEBHOOK_BACKOFF", time.Second),
				MaxBackoff:    time.Minute,
				DuplicateRate: rate("BANK_WEBHOOK_DUPLICATE_RATE"),
				ReorderRate:   rate("BANK_WEBHOOK_REORDER_RATE"),
				ReorderDelay:  duration("BANK_WEBHOOK_REORDER_DELAY", 3*time.Second),
			},
		},
	}
	if c.APIKey == "" {
		errs = append(errs, errors.New("BANK_API_KEY is required"))
	}
	if c.Options.Webhooks.Secret == "" {
		errs = append(errs, errors.New("BANK_WEBHOOK_SECRET is required"))
	}
	for _, raw := range strings.Split(getenv("BANK_WEBHOOK_URLS"), ",") {
		if raw = strings.TrimSpace(raw); raw == "" {
			continue
		}
		u, err := url.Parse(raw)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			fail("BANK_WEBHOOK_URLS", "a comma-separated list of http(s) URLs")
			continue
		}
		c.Options.Webhooks.URLs = append(c.Options.Webhooks.URLs, raw)
	}
	host, _, err := net.SplitHostPort(c.Addr)
	switch allow := boolean("BANK_ALLOW_NON_LOOPBACK"); {
	case err != nil:
		fail("BANK_ADDR", "host:port")
	case !allow && !loopback(host):
		errs = append(errs, errors.New("BANK_ADDR is not a loopback address; set BANK_ALLOW_NON_LOOPBACK=true to allow it (for example inside a container)"))
	}
	return c, errors.Join(errs...)
}

func loopback(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
