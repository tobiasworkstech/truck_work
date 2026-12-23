package notification

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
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
	// staffEmail receives notices that need a person.
	staffEmail string
}

// SetStaffEmail sets where staff notices go.
func (p *Processor) SetStaffEmail(addr string) { p.staffEmail = addr }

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
	if err := p.subscribe(ctx, events.StreamJobs, events.SubjectJobOffered, "notification-jobs-offered", p.handleJobOffered); err != nil {
		return err
	}
	if err := p.subscribe(ctx, events.StreamBookings, events.SubjectBookingDeclined, "notification-bookings-declined", p.handleBookingDeclined); err != nil {
		return err
	}
	if err := p.subscribe(ctx, events.StreamInvoices, events.SubjectInvoicePaid, "notification-invoices-paid", p.handleInvoicePaid); err != nil {
		return err
	}
	if err := p.subscribe(ctx, events.StreamPayments, events.SubjectPaymentReturned, "notification-payments-returned", p.handlePaymentReturned); err != nil {
		return err
	}
	if err := p.subscribe(ctx, events.StreamTrucks, events.SubjectTruckDefectReported, "notification-trucks-defect", p.handleTruckDefect); err != nil {
		return err
	}
	if err := p.subscribe(ctx, events.StreamTickets, events.SubjectTicketDisputed, "notification-tickets-disputed", p.handleTicketDisputed); err != nil {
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
	// An order is announced once, not once per load.
	if e.OrderID != "" && e.LoadNumber > 1 {
		return nil
	}
	body := fmt.Sprintf("Your job has been created. Pickup: %s → %s", e.Pickup, e.Dropoff)
	if e.OrderID != "" && e.LoadsOrdered > 1 {
		body = fmt.Sprintf("Your order of %d loads has been created. Pickup: %s → %s", e.LoadsOrdered, e.Pickup, e.Dropoff)
	}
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

func (p *Processor) handleJobOffered(ctx context.Context, msg jetstream.Msg) error {
	var env events.Envelope
	if err := json.Unmarshal(msg.Data(), &env); err != nil {
		return err
	}
	ctx, span := events.StartConsumeSpan(ctx, env, "notification-svc")
	defer span.End()
	var e events.JobOffered
	if err := json.Unmarshal(env.Data, &e); err != nil {
		return err
	}
	// An offer that has already run out is no longer news.
	if e.DriverID == "" || (e.ExpiresAt != nil && !e.ExpiresAt.After(time.Now())) {
		return nil
	}
	return p.dispatch(ctx, env, notify.ChannelSMS, e.DriverID, "New job offer", offerText(e))
}

func offerText(e events.JobOffered) string {
	body := fmt.Sprintf("New job offer. Pickup: %s → %s", e.Pickup, e.Dropoff)
	if e.ExpiresAt != nil {
		body += ". Answer by " + e.ExpiresAt.UTC().Format("15:04 MST")
	}
	return body
}

func (p *Processor) handleBookingDeclined(ctx context.Context, msg jetstream.Msg) error {
	var env events.Envelope
	if err := json.Unmarshal(msg.Data(), &env); err != nil {
		return err
	}
	ctx, span := events.StartConsumeSpan(ctx, env, "notification-svc")
	defer span.End()
	var e events.BookingDeclined
	if err := json.Unmarshal(env.Data, &e); err != nil {
		return err
	}
	if e.CustomerID == "" {
		return nil
	}
	body := "Your haul request was declined: " + e.Reason
	return p.dispatch(ctx, env, notify.ChannelSMS, e.CustomerID, "Request declined", body)
}

func (p *Processor) handleInvoicePaid(ctx context.Context, msg jetstream.Msg) error {
	var env events.Envelope
	if err := json.Unmarshal(msg.Data(), &env); err != nil {
		return err
	}
	ctx, span := events.StartConsumeSpan(ctx, env, "notification-svc")
	defer span.End()
	var e events.InvoicePaid
	if err := json.Unmarshal(env.Data, &e); err != nil {
		return err
	}
	if e.CustomerID == "" {
		return nil
	}
	return p.dispatch(ctx, env, notify.ChannelEmail, e.CustomerID, "Invoice paid", receiptText(e))
}

func receiptText(e events.InvoicePaid) string {
	return fmt.Sprintf("Receipt: invoice %s for $%s is paid. Simulated payment, no real money moved.",
		e.InvoiceID, dollars(e.AmountCents))
}

func dollars(cents int64) string { return fmt.Sprintf("%d.%02d", cents/100, cents%100) }

// handlePaymentReturned tells staff; the address is configuration, not a user.
func (p *Processor) handlePaymentReturned(ctx context.Context, msg jetstream.Msg) error {
	var e events.PaymentReturned
	env, err := decode(msg.Data(), &e)
	if err != nil {
		return err
	}
	ctx, span := events.StartConsumeSpan(ctx, env, "notification-svc")
	defer span.End()
	body := fmt.Sprintf("The payment of $%s for %s %s was returned by the bank. It needs attention. Simulated payment, no real money moved.",
		dollars(e.AmountCents), e.Kind, e.SubjectID)
	return p.tellStaff(ctx, env, "Payment returned", body)
}

func (p *Processor) handleTruckDefect(ctx context.Context, msg jetstream.Msg) error {
	var e events.TruckDefectReported
	env, err := decode(msg.Data(), &e)
	if err != nil {
		return err
	}
	ctx, span := events.StartConsumeSpan(ctx, env, "notification-svc")
	defer span.End()
	return p.tellStaff(ctx, env, "Unsafe truck reported", defectText(e))
}

func defectText(e events.TruckDefectReported) string {
	return fmt.Sprintf("Truck %s was reported unsafe and set to maintenance. Failed: %s. See inspection %s.",
		e.TruckName, strings.Join(e.FailedCodes, ", "), e.InspectionID)
}

// handleTicketDisputed tells staff without the customer's words, which they
// read in the application.
func (p *Processor) handleTicketDisputed(ctx context.Context, msg jetstream.Msg) error {
	var e events.TicketDisputed
	env, err := decode(msg.Data(), &e)
	if err != nil {
		return err
	}
	ctx, span := events.StartConsumeSpan(ctx, env, "notification-svc")
	defer span.End()
	return p.tellStaff(ctx, env, "Ticket disputed",
		fmt.Sprintf("A customer disputed ticket %s. Its invoice is on hold until the dispute is resolved.", e.TicketID))
}

func decode(data []byte, into any) (events.Envelope, error) {
	var env events.Envelope
	if err := json.Unmarshal(data, &env); err != nil {
		return env, err
	}
	return env, json.Unmarshal(env.Data, into)
}

func (p *Processor) tellStaff(ctx context.Context, env events.Envelope, subject, body string) error {
	to := p.staffEmail
	if to == "" {
		to = "billing@truckwork.local"
	}
	if err := p.notify.Send(ctx, notify.Message{Channel: notify.ChannelEmail, To: to, Subject: subject, Body: body}); err != nil {
		return fmt.Errorf("provider send: %w", err)
	}
	return p.store.LogNotification(ctx, env.ID, string(notify.ChannelEmail), to, subject, body)
}
