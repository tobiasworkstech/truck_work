package notify

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
)

// recorder is a fake Provider that captures every Message it receives
// and returns a canned error, so tests can assert both routing and
// error propagation.
type recorder struct {
	got []Message
	err error
}

func (r *recorder) Send(_ context.Context, m Message) error {
	r.got = append(r.got, m)
	return r.err
}

// Every channel must land on its own provider and nowhere else — a
// routing regression here would silently send SMS bodies to email.
func TestRouterDispatchesByChannel(t *testing.T) {
	cases := []Channel{ChannelSMS, ChannelEmail, ChannelPush}
	for _, ch := range cases {
		t.Run(string(ch), func(t *testing.T) {
			sms, email, push := &recorder{}, &recorder{}, &recorder{}
			r := NewRouter(sms, email, push)
			want := map[Channel]*recorder{ChannelSMS: sms, ChannelEmail: email, ChannelPush: push}

			m := Message{Channel: ch, To: "someone", Subject: "s", Body: "b"}
			if err := r.Send(context.Background(), m); err != nil {
				t.Fatalf("Send(%s): %v", ch, err)
			}
			for c, rec := range want {
				if c == ch {
					if len(rec.got) != 1 || rec.got[0].To != "someone" {
						t.Errorf("provider %s got %v, want exactly the sent message", c, rec.got)
					}
				} else if len(rec.got) != 0 {
					t.Errorf("provider %s received %d messages, want 0", c, len(rec.got))
				}
			}
		})
	}
}

func TestRouterRejectsUnknownChannel(t *testing.T) {
	r := NewRouter(&recorder{}, &recorder{}, &recorder{})
	if err := r.Send(context.Background(), Message{Channel: "carrier-pigeon"}); err == nil {
		t.Fatal("Send with unknown channel = nil error, want error")
	}
}

// Provider errors must propagate so the NATS consumer Naks and the
// message is redelivered.
func TestRouterPropagatesProviderError(t *testing.T) {
	boom := errors.New("twilio 500")
	r := NewRouter(&recorder{err: boom}, &recorder{}, &recorder{})
	if err := r.Send(context.Background(), Message{Channel: ChannelSMS}); !errors.Is(err, boom) {
		t.Fatalf("Send error = %v, want %v", err, boom)
	}
}

// The dev provider must never fail — a non-nil error would make the
// consumer Nak and redeliver forever in local stacks.
func TestLogProviderAlwaysSucceeds(t *testing.T) {
	l := NewLog(slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err := l.Send(context.Background(), Message{Channel: ChannelSMS, To: "x"}); err != nil {
		t.Fatalf("Log.Send = %v, want nil", err)
	}
}
