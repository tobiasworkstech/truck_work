package invite

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/tobiasworkstech/truck_work/pkg/notify"
)

type fakeProvider struct {
	got notify.Message
	err error
}

func (f *fakeProvider) Send(_ context.Context, m notify.Message) error {
	f.got = m
	return f.err
}

func discard() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func TestMailerBuildsInviteEmail(t *testing.T) {
	prov := &fakeProvider{}
	m := NewMailer(prov, "no-reply@truckwork.local", discard())

	err := m.Send(context.Background(), Details{
		To: "john@x.com", Username: "john@x.com",
		TempPassword: "Tmp-1234", LoginURL: "http://localhost:8090/oauth/login", Role: "driver",
	})
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	if prov.got.Channel != notify.ChannelEmail || prov.got.To != "john@x.com" {
		t.Errorf("message routed wrong: channel=%s to=%s", prov.got.Channel, prov.got.To)
	}
	if !strings.Contains(prov.got.Subject, "driver") {
		t.Errorf("subject = %q, want it to mention the role", prov.got.Subject)
	}
	for _, want := range []string{"john@x.com", "Tmp-1234", "http://localhost:8090/oauth/login", "first sign-in"} {
		if !strings.Contains(prov.got.Body, want) {
			t.Errorf("body missing %q:\n%s", want, prov.got.Body)
		}
	}
}

// A provider failure surfaces (the Service ignores it, but Send must
// report + log so the caller can decide) — never a panic, never silent.
func TestMailerPropagatesProviderError(t *testing.T) {
	boom := errors.New("smtp down")
	m := NewMailer(&fakeProvider{err: boom}, "no-reply@truckwork.local", discard())
	if err := m.Send(context.Background(), Details{To: "a@b.c", Role: "customer"}); !errors.Is(err, boom) {
		t.Fatalf("err = %v, want %v", err, boom)
	}
}
