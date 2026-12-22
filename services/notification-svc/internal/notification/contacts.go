package notification

import "context"

// Contacts resolves a user UUID (the JWT sub on the event) into a
// channel-native address: phone for SMS, email for email, device
// token for push. Today every implementation is a no-op that returns
// the UUID unchanged so notification_log preserves the existing
// shape; a real impl (PR B) HTTP-calls dispatch-svc and
// truck/driver-svc to pull the contact off the user record.
type Contacts interface {
	PhoneFor(ctx context.Context, userSub string) (string, error)
	EmailFor(ctx context.Context, userSub string) (string, error)
	PushTokenFor(ctx context.Context, userSub string) (string, error)
}

// NoopContacts is the dev-default Contacts impl: returns the user
// sub UUID for every lookup. With the dev-default Log notify provider
// this means notification_log keeps the same recipient_id shape it
// had before the Provider refactor — every existing dashboard query
// keeps working.
type NoopContacts struct{}

func (NoopContacts) PhoneFor(_ context.Context, sub string) (string, error) {
	return sub, nil
}

func (NoopContacts) EmailFor(_ context.Context, sub string) (string, error) {
	return sub, nil
}

func (NoopContacts) PushTokenFor(_ context.Context, sub string) (string, error) {
	return sub, nil
}
