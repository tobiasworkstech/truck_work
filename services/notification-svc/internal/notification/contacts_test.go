package notification

import (
	"context"
	"testing"
)

// NoopContacts must return the user sub unchanged on every channel —
// that's the documented contract that keeps notification_log's
// recipient_id column in the pre-Provider-refactor shape, which the
// Grafana dashboard queries depend on.
func TestNoopContactsReturnsSubUnchanged(t *testing.T) {
	const sub = "22222222-2222-2222-2222-222222222222"
	c := NoopContacts{}
	ctx := context.Background()

	lookups := map[string]func() (string, error){
		"phone": func() (string, error) { return c.PhoneFor(ctx, sub) },
		"email": func() (string, error) { return c.EmailFor(ctx, sub) },
		"push":  func() (string, error) { return c.PushTokenFor(ctx, sub) },
	}
	for name, fn := range lookups {
		t.Run(name, func(t *testing.T) {
			got, err := fn()
			if err != nil {
				t.Fatalf("%s lookup: %v", name, err)
			}
			if got != sub {
				t.Errorf("%s lookup = %q, want sub %q unchanged", name, got, sub)
			}
		})
	}
}
