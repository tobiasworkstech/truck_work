package auth

import (
	"errors"
	"os"
)

// CheckMode enforces a fail-closed auth posture at startup.
//
// Running with auth disabled means every route is unauthenticated AND all
// server-side tenant scoping (which is gated on the presence of verified
// claims) is skipped — i.e. full data exposure. That must never happen by
// accident, so a service may run auth-off ONLY when the operator has
// explicitly opted in via INSECURE_ALLOW_NO_AUTH=true.
//
// Without auth and without the opt-in, this returns an error and the
// caller should refuse to start. Dev tooling (docker-compose, make run-*,
// rebuild.sh) sets the flag deliberately; a production deployment that
// forgets to enable auth fails closed instead of silently serving open.
func CheckMode(enabled bool) error {
	if enabled {
		return nil
	}
	if insecureOptIn(os.Getenv("INSECURE_ALLOW_NO_AUTH")) {
		return nil
	}
	return errors.New("auth is disabled and INSECURE_ALLOW_NO_AUTH is not set — refusing to start unauthenticated. Set AUTH_ENABLED=true (recommended), or INSECURE_ALLOW_NO_AUTH=true to deliberately opt into insecure dev mode")
}

func insecureOptIn(v string) bool {
	switch v {
	case "1", "true", "TRUE", "True", "yes":
		return true
	}
	return false
}

// CheckDevLogin refuses to start with authentication on and the dev-login
// bypass enabled unless INSECURE_ALLOW_DEV_LOGIN=true is set. Dev login
// accepts fixed, publicly known bearer tokens, so it must be a deliberate
// choice. With auth off no token is checked, so there is nothing to guard
// here (CheckMode covers that case).
func CheckDevLogin(authEnabled, devLogin bool) error {
	if !authEnabled || !devLogin {
		return nil
	}
	if insecureOptIn(os.Getenv("INSECURE_ALLOW_DEV_LOGIN")) {
		return nil
	}
	return errors.New("dev login is enabled and INSECURE_ALLOW_DEV_LOGIN is not set — refusing to accept fixed dev tokens. Set DEV_LOGIN_ENABLED=false (recommended), or INSECURE_ALLOW_DEV_LOGIN=true for local development")
}
