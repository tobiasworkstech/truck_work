package tracking

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/nats-io/nats.go/jetstream"

	"github.com/tobiasworkstech/truck_work/pkg/events"
)

// Consumer projects job-ownership facts off the JOBS stream into
// tracking_job_access: jobs.created carries the customer, jobs.assigned
// the driver. The projection is what HandleHistory consults to scope
// driver/customer reads — tracking-svc has no synchronous line to
// dispatch-svc. Upserts are idempotent so at-least-once delivery is
// safe without envelope-ID dedupe.
type Consumer struct {
	js   jetstream.JetStream
	repo *Repo
	log  *slog.Logger
}

func NewConsumer(js jetstream.JetStream, repo *Repo, log *slog.Logger) *Consumer {
	return &Consumer{js: js, repo: repo, log: log}
}

func (c *Consumer) Run(ctx context.Context) error {
	if err := c.subscribe(ctx, events.SubjectJobCreated, "tracking-jobs-created", c.applyJobCreated); err != nil {
		return err
	}
	if err := c.subscribe(ctx, events.SubjectJobAssigned, "tracking-jobs-assigned", c.applyJobAssigned); err != nil {
		return err
	}
	if err := c.subscribe(ctx, events.SubjectJobUnassigned, "tracking-jobs-unassigned", c.applyJobUnassigned); err != nil {
		return err
	}
	return c.subscribe(ctx, events.SubjectJobStatusChanged, "tracking-jobs-status", c.applyStatusChanged)
}

func (c *Consumer) subscribe(ctx context.Context, subject, durable string, handler func(context.Context, []byte) error) error {
	cons, err := c.js.CreateOrUpdateConsumer(ctx, events.StreamJobs, jetstream.ConsumerConfig{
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
	cc, err := cons.Consume(func(msg jetstream.Msg) {
		if err := handler(ctx, msg.Data()); err != nil {
			c.log.Error("project job access", "subject", subject, "err", err)
			_ = msg.Nak()
			return
		}
		_ = msg.Ack()
	})
	if err != nil {
		return fmt.Errorf("consume %s: %w", durable, err)
	}
	c.log.Info("subscribed", "subject", subject, "durable", durable)
	go func() {
		<-ctx.Done()
		cc.Stop()
	}()
	return nil
}

// applyJobCreated / applyJobAssigned take raw envelope bytes (not a
// jetstream.Msg) so integration tests can drive them without NATS.

func (c *Consumer) applyJobCreated(ctx context.Context, data []byte) error {
	var env events.Envelope
	if err := json.Unmarshal(data, &env); err != nil {
		return fmt.Errorf("envelope: %w", err)
	}
	var e events.JobCreated
	if err := json.Unmarshal(env.Data, &e); err != nil {
		return fmt.Errorf("payload: %w", err)
	}
	jobID, err := uuid.Parse(e.JobID)
	if err != nil {
		return fmt.Errorf("invalid job_id %q: %w", e.JobID, err)
	}
	access := JobAccess{JobID: jobID}
	if cid, err := uuid.Parse(e.CustomerID); err == nil {
		access.CustomerID = &cid
	}
	return c.repo.UpsertJobAccess(ctx, access)
}

func (c *Consumer) applyJobAssigned(ctx context.Context, data []byte) error {
	var env events.Envelope
	if err := json.Unmarshal(data, &env); err != nil {
		return fmt.Errorf("envelope: %w", err)
	}
	var e events.JobAssigned
	if err := json.Unmarshal(env.Data, &e); err != nil {
		return fmt.Errorf("payload: %w", err)
	}
	jobID, err := uuid.Parse(e.JobID)
	if err != nil {
		return fmt.Errorf("invalid job_id %q: %w", e.JobID, err)
	}
	access := JobAccess{
		JobID: jobID, Seq: e.Seq,
		PickupLat: e.PickupLat, PickupLng: e.PickupLng,
		DropoffLat: e.DropoffLat, DropoffLng: e.DropoffLng,
	}
	if cid, err := uuid.Parse(e.CustomerID); err == nil {
		access.CustomerID = &cid
	}
	if did, err := uuid.Parse(e.DriverID); err == nil {
		access.DriverID = &did
	}
	return c.repo.UpsertJobAccess(ctx, access)
}

func (c *Consumer) applyJobUnassigned(ctx context.Context, data []byte) error {
	var env events.Envelope
	if err := json.Unmarshal(data, &env); err != nil {
		return fmt.Errorf("envelope: %w", err)
	}
	var e events.JobUnassigned
	if err := json.Unmarshal(env.Data, &e); err != nil {
		return fmt.Errorf("payload: %w", err)
	}
	jobID, err := uuid.Parse(e.JobID)
	if err != nil {
		return fmt.Errorf("invalid job_id %q: %w", e.JobID, err)
	}
	return c.repo.RevokeDriver(ctx, jobID, e.Seq)
}

func (c *Consumer) applyStatusChanged(ctx context.Context, data []byte) error {
	var env events.Envelope
	if err := json.Unmarshal(data, &env); err != nil {
		return fmt.Errorf("envelope: %w", err)
	}
	var e events.JobStatusChanged
	if err := json.Unmarshal(env.Data, &e); err != nil {
		return fmt.Errorf("payload: %w", err)
	}
	jobID, err := uuid.Parse(e.JobID)
	if err != nil {
		return fmt.Errorf("invalid job_id %q: %w", e.JobID, err)
	}
	return c.repo.SetJobStatus(ctx, jobID, e.To, e.Seq)
}
