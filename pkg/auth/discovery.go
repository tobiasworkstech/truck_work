package auth

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
)

// DiscoveryTimeout bounds how long a service waits at boot for the identity
// provider before it gives up.
const DiscoveryTimeout = 75 * time.Second

var (
	retryFirstDelay = time.Second
	retryMaxDelay   = 10 * time.Second
)

// Retry calls fn with exponential backoff until it succeeds, limit elapses or
// ctx is cancelled. It returns the last error from fn when it gives up.
func Retry(ctx context.Context, limit time.Duration, fn func() error) error {
	deadline := time.Now().Add(limit)
	delay := retryFirstDelay
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		err := fn()
		if err == nil {
			return nil
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return fmt.Errorf("gave up after %s: %w", limit, err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(min(delay, remaining)):
		}
		delay = min(delay*2, retryMaxDelay)
	}
}

// NewVerifierWithRetry is NewVerifier for service boot, where the identity
// provider may still be starting.
func NewVerifierWithRetry(ctx context.Context, issuer, clientID string, limit time.Duration) (*Verifier, error) {
	// A per-request timeout keeps one hung connection from using up the limit.
	// The context itself must stay long-lived: the provider keeps using it.
	ctx = oidc.ClientContext(ctx, &http.Client{Timeout: 10 * time.Second})
	var v *Verifier
	err := Retry(ctx, limit, func() error {
		var err error
		v, err = NewVerifier(ctx, issuer, clientID)
		return err
	})
	if err != nil {
		return nil, err
	}
	return v, nil
}
