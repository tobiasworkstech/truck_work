package events

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/nats-io/nats.go/jetstream"
)

const (
	StreamJobs     = "JOBS"
	StreamTickets  = "TICKETS"
	StreamTracking = "TRACKING"
	StreamInvoices = "INVOICES"
	StreamPayouts  = "PAYOUTS"

	SubjectJobCreated       = "jobs.created"
	SubjectJobAssigned      = "jobs.assigned"
	SubjectJobStatusChanged = "jobs.status_changed"

	SubjectTicketCreated   = "tickets.created"
	SubjectTicketCompleted = "tickets.completed"

	SubjectTrackingPinged    = "tracking.pinged"
	SubjectGeofenceEntered   = "tracking.geofence_entered"
	SubjectGeofenceExited    = "tracking.geofence_exited"

	SubjectJobCompleted = "jobs.completed"

	SubjectInvoiceCreated = "invoices.created"
	SubjectPayoutPaid     = "payouts.paid"
)

type Envelope struct {
	ID          string          `json:"id"`
	Type        string          `json:"type"`
	Source      string          `json:"source"`
	Time        time.Time       `json:"time"`
	SpecVersion string          `json:"specversion"`
	Data        json.RawMessage `json:"data"`
	// W3C trace context — set at publish time from the active span so
	// the downstream consumer can link its own span to the originating
	// HTTP request. CloudEvents 1.0 reserves "distributedtracing"
	// extension attribute names but JetStream consumers in this repo
	// own both ends, so we use shorter names here. Omitempty so old
	// envelopes deserialised from the outbox still parse.
	TraceParent string `json:"traceparent,omitempty"`
	TraceState  string `json:"tracestate,omitempty"`
}

type JobCreated struct {
	JobID      string    `json:"job_id"`
	CustomerID string    `json:"customer_id"`
	Pickup     string    `json:"pickup"`
	Dropoff    string    `json:"dropoff"`
	Scheduled  time.Time `json:"scheduled_at"`
}

type JobAssigned struct {
	JobID      string   `json:"job_id"`
	CustomerID string   `json:"customer_id,omitempty"`
	DriverID   string   `json:"driver_id"`
	PickupLat  *float64 `json:"pickup_lat,omitempty"`
	PickupLng  *float64 `json:"pickup_lng,omitempty"`
	DropoffLat *float64 `json:"dropoff_lat,omitempty"`
	DropoffLng *float64 `json:"dropoff_lng,omitempty"`
}

type JobStatusChanged struct {
	JobID string `json:"job_id"`
	From  string `json:"from"`
	To    string `json:"to"`
}

type JobCompleted struct {
	JobID      string `json:"job_id"`
	CustomerID string `json:"customer_id"`
	DriverID   string `json:"driver_id,omitempty"`
	Pickup     string `json:"pickup"`
	Dropoff    string `json:"dropoff"`
}

type TicketCreated struct {
	TicketID string `json:"ticket_id"`
	JobID    string `json:"job_id"`
	DriverID string `json:"driver_id"`
}

type TicketCompleted struct {
	TicketID  string   `json:"ticket_id"`
	JobID     string   `json:"job_id"`
	DriverID  string   `json:"driver_id"`
	PhotoKeys []string `json:"photo_keys"`
}

type TrackingPinged struct {
	JobID     string    `json:"job_id"`
	DriverID  string    `json:"driver_id"`
	Latitude  float64   `json:"latitude"`
	Longitude float64   `json:"longitude"`
	Accuracy  float64   `json:"accuracy"`
	Heading   float64   `json:"heading"`
	Speed     float64   `json:"speed"`
	PingedAt  time.Time `json:"pinged_at"`
}

// GeofenceEntered fires the first ping a driver is detected inside a
// zone they were not in at the previous ping. The downstream
// dispatch/notification consumers use this to auto-transition job
// status and ping the customer without the driver having to tap a
// button.
type GeofenceEntered struct {
	ZoneID    string    `json:"zone_id"`
	ZoneLabel string    `json:"zone_label"`
	DriverID  string    `json:"driver_id"`
	JobID     string    `json:"job_id"`
	Latitude  float64   `json:"latitude"`
	Longitude float64   `json:"longitude"`
	EnteredAt time.Time `json:"entered_at"`
}

// GeofenceExited is the symmetric event — first ping after the driver
// has left a zone they were previously inside.
type GeofenceExited struct {
	ZoneID    string    `json:"zone_id"`
	ZoneLabel string    `json:"zone_label"`
	DriverID  string    `json:"driver_id"`
	JobID     string    `json:"job_id"`
	Latitude  float64   `json:"latitude"`
	Longitude float64   `json:"longitude"`
	ExitedAt  time.Time `json:"exited_at"`
}

type InvoiceCreated struct {
	InvoiceID  string  `json:"invoice_id"`
	CustomerID string  `json:"customer_id"`
	Amount     float64 `json:"amount"`
}

type PayoutPaid struct {
	PayoutID string    `json:"payout_id"`
	JobID    string    `json:"job_id,omitempty"`
	DriverID string    `json:"driver_id"`
	Amount   float64   `json:"amount"`
	PaidAt   time.Time `json:"paid_at"`
}

// Publisher writes envelopes to the transactional outbox. The actual
// NATS JetStream publish happens asynchronously inside the Drainer
// started in main; callers either use Publish (the back-compat path,
// which opens its own short tx) or PublishWithTx (the atomicity-
// preserving path, which writes the outbox row inside the caller's
// data-write transaction).
type Publisher struct {
	js     jetstream.JetStream
	pool   *pgxpool.Pool
	store  *pgOutbox
	source string
	hooks  []func(subject string, err error)
}

// NewPublisher builds a Publisher backed by the per-service Postgres
// outbox. The JetStream handle is still required so the drainer (which
// shares the same handle) can publish on the producer's behalf; the
// pool is what makes the outbox transactional.
func NewPublisher(js jetstream.JetStream, pool *pgxpool.Pool, source string) *Publisher {
	return &Publisher{
		js:     js,
		pool:   pool,
		store:  NewPgxOutbox(pool),
		source: source,
	}
}

// OnPublish is kept for source-side metrics that observe enqueue
// outcomes (DB insert success/failure). The drainer has its own
// OnPublish for the actual NATS publish results — wire both in main.
func (p *Publisher) OnPublish(fn func(subject string, err error)) {
	p.hooks = append(p.hooks, fn)
}

// Publish enqueues an envelope into the outbox using its own
// transaction. Use this only when the caller has no transaction handy
// — atomicity with the preceding data write is best-effort (a crash
// between data commit and this call drops the event). The drainer will
// still retry NATS-side failures durably.
func (p *Publisher) Publish(ctx context.Context, subject string, payload any) error {
	id, body, err := newEnvelope(ctx, p.source, subject, payload)
	if err != nil {
		return err
	}
	insertErr := p.store.InsertOwnTx(ctx, OutboxRow{
		ID:       id,
		Source:   p.source,
		Subject:  subject,
		Envelope: body,
	})
	for _, h := range p.hooks {
		h(subject, insertErr)
	}
	if insertErr != nil {
		return fmt.Errorf("enqueue %s: %w", subject, insertErr)
	}
	return nil
}

// PublishWithTx enqueues an envelope into the outbox inside the
// caller's transaction. This is the only call shape that preserves
// strict atomicity between the data row and the resulting event: if
// the caller's commit succeeds the outbox row is durable; if it
// rolls back nothing was ever queued.
func (p *Publisher) PublishWithTx(ctx context.Context, tx pgx.Tx, subject string, payload any) error {
	id, body, err := newEnvelope(ctx, p.source, subject, payload)
	if err != nil {
		return err
	}
	insertErr := p.store.InsertTx(ctx, tx, OutboxRow{
		ID:       id,
		Source:   p.source,
		Subject:  subject,
		Envelope: body,
	})
	for _, h := range p.hooks {
		h(subject, insertErr)
	}
	if insertErr != nil {
		return fmt.Errorf("enqueue %s: %w", subject, insertErr)
	}
	return nil
}

func EnsureStreams(ctx context.Context, js jetstream.JetStream) error {
	streams := []jetstream.StreamConfig{
		{
			Name:      StreamJobs,
			Subjects:  []string{"jobs.>"},
			Retention: jetstream.LimitsPolicy,
			Storage:   jetstream.FileStorage,
			MaxAge:    30 * 24 * time.Hour,
		},
		{
			Name:      StreamTickets,
			Subjects:  []string{"tickets.>"},
			Retention: jetstream.LimitsPolicy,
			Storage:   jetstream.FileStorage,
			MaxAge:    30 * 24 * time.Hour,
		},
		{
			Name:      StreamTracking,
			Subjects:  []string{"tracking.>"},
			Retention: jetstream.LimitsPolicy,
			Storage:   jetstream.FileStorage,
			MaxAge:    7 * 24 * time.Hour,
		},
		{
			Name:      StreamInvoices,
			Subjects:  []string{"invoices.>"},
			Retention: jetstream.LimitsPolicy,
			Storage:   jetstream.FileStorage,
			MaxAge:    30 * 24 * time.Hour,
		},
		{
			Name:      StreamPayouts,
			Subjects:  []string{"payouts.>"},
			Retention: jetstream.LimitsPolicy,
			Storage:   jetstream.FileStorage,
			MaxAge:    30 * 24 * time.Hour,
		},
	}
	for _, s := range streams {
		if _, err := js.CreateOrUpdateStream(ctx, s); err != nil {
			return fmt.Errorf("ensure stream %s: %w", s.Name, err)
		}
	}
	return nil
}
