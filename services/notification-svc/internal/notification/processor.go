package notification

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/nats-io/nats.go/jetstream"

	"github.com/tobiasworkstech/truck_work/pkg/events"
	"github.com/tobiasworkstech/truck_work/pkg/notify"
	"github.com/tobiasworkstech/truck_work/services/notification-svc/internal/store"
)

type Processor struct {
	js       jetstream.JetStream
	store    *store.Store
	notify   *notify.Router
	contacts Contacts
	log      *slog.Logger
}

// NewProcessor wires the JetStream consumer to a Router (the
// transport-agnostic dispatch table) and a Contacts resolver (the
// UUID → channel-address lookup). Dev passes the same notify.Log
// for every channel and NoopContacts; staging swaps in real
// Provider impls and an HTTP-backed Contacts impl.
func NewProcessor(js jetstream.JetStream, st *store.Store, n *notify.Router, c Contacts, log *slog.Logger) *Processor {
	return &Processor{js: js, store: st, notify: n, contacts: c, log: log}
}

func (p *Processor) Start(ctx context.Context) error {
	if err := p.subscribe(ctx, events.StreamJobs, events.SubjectJobCreated, "notification-jobs-created", p.handleJobCreated); err != nil {
		return err
	}
	if err := p.subscribe(ctx, events.StreamInvoices, events.SubjectInvoiceCreated, "notification-invoices-created", p.handleInvoiceCreated); err != nil {
		return err
	}
	if err := p.subscribe(ctx, events.StreamPayouts, events.SubjectPayoutPaid, "notification-payouts-paid", p.handlePayoutPaid); err != nil {
		return err
	}
	return nil
}

func (p *Processor) subscribe(ctx context.Context, streamName, subject, durable string, handler func(context.Context, jetstream.Msg) error) error {
	cons, err := p.js.CreateOrUpdateConsumer(ctx, streamName, jetstream.ConsumerConfig{
		Durable:       durable,
		FilterSubject: subject,
		DeliverPolicy: jetstream.DeliverAllPolicy,
		AckPolicy:     jetstream.AckExplicitPolicy,
		AckWait:       30 * time.Second,
		MaxAckPending: 64,
	})
	if err != nil {
		return fmt.Errorf("create consumer %s: %w", durable, err)
	}
	it, err := cons.Consume(func(msg jetstream.Msg) {
		if err := handler(ctx, msg); err != nil {
			p.log.Error("process message", "subject", subject, "err", err)
			_ = msg.Nak()
			return
		}
		_ = msg.Ack()
	})
	if err != nil {
		return fmt.Errorf("consume %s: %w", durable, err)
	}
	p.log.Info("subscribed", "subject", subject, "durable", durable)
	go func() {
		<-ctx.Done()
		it.Stop()
	}()
	return nil
}

// dispatch is the shared tail: resolve recipient, send via Provider,
// then log the outcome. Lookup errors don't fail the consumer — they
// land in the audit row with recipient=user_sub so the gap is
// visible without re-queueing. Send errors DO fail the consumer so
// transient provider blips get retried via NATS.
func (p *Processor) dispatch(ctx context.Context, env events.Envelope, channel notify.Channel, userSub, subject, body string) error {
	recipient := userSub
	switch channel {
	case notify.ChannelSMS:
		if v, err := p.contacts.PhoneFor(ctx, userSub); err == nil {
			recipient = v
		} else {
			p.log.WarnContext(ctx, "contact lookup failed; using sub as recipient",
				"channel", channel, "user_sub", userSub, "err", err)
		}
	case notify.ChannelEmail:
		if v, err := p.contacts.EmailFor(ctx, userSub); err == nil {
			recipient = v
		} else {
			p.log.WarnContext(ctx, "contact lookup failed; using sub as recipient",
				"channel", channel, "user_sub", userSub, "err", err)
		}
	case notify.ChannelPush:
		if v, err := p.contacts.PushTokenFor(ctx, userSub); err == nil {
			recipient = v
		} else {
			p.log.WarnContext(ctx, "contact lookup failed; using sub as recipient",
				"channel", channel, "user_sub", userSub, "err", err)
		}
	}

	if err := p.notify.Send(ctx, notify.Message{
		Channel: channel,
		To:      recipient,
		Subject: subject,
		Body:    body,
		UserSub: userSub,
	}); err != nil {
		return fmt.Errorf("provider send: %w", err)
	}
	return p.store.LogNotification(ctx, env.ID, string(channel), recipient, subject, body)
}

func (p *Processor) handleJobCreated(ctx context.Context, msg jetstream.Msg) error {
	var env events.Envelope
	if err := json.Unmarshal(msg.Data(), &env); err != nil {
		return err
	}
	ctx, span := events.StartConsumeSpan(ctx, env, "notification-svc")
	defer span.End()
	var e events.JobCreated
	if err := json.Unmarshal(env.Data, &e); err != nil {
		return err
	}
	body := fmt.Sprintf("Your job has been created. Pickup: %s → %s", e.Pickup, e.Dropoff)
	return p.dispatch(ctx, env, notify.ChannelSMS, e.CustomerID, "Job created", body)
}

func (p *Processor) handleInvoiceCreated(ctx context.Context, msg jetstream.Msg) error {
	var env events.Envelope
	if err := json.Unmarshal(msg.Data(), &env); err != nil {
		return err
	}
	ctx, span := events.StartConsumeSpan(ctx, env, "notification-svc")
	defer span.End()
	var e events.InvoiceCreated
	if err := json.Unmarshal(env.Data, &e); err != nil {
		return err
	}
	// Never email a customer about an invoice with nothing to pay.
	if e.CustomerID == "" || e.Amount <= 0 {
		return nil
	}
	body := fmt.Sprintf("Invoice %s for $%.2f is ready for payment.", e.InvoiceID, e.Amount)
	return p.dispatch(ctx, env, notify.ChannelEmail, e.CustomerID, "New invoice generated", body)
}

func (p *Processor) handlePayoutPaid(ctx context.Context, msg jetstream.Msg) error {
	var env events.Envelope
	if err := json.Unmarshal(msg.Data(), &env); err != nil {
		return err
	}
	ctx, span := events.StartConsumeSpan(ctx, env, "notification-svc")
	defer span.End()
	var e events.PayoutPaid
	if err := json.Unmarshal(env.Data, &e); err != nil {
		return err
	}
	body := fmt.Sprintf("Payout %s for $%.2f has been processed.", e.PayoutID, e.Amount)
	return p.dispatch(ctx, env, notify.ChannelSMS, e.DriverID, "Payout processed", body)
}
