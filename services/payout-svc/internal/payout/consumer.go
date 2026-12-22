package payout

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/nats-io/nats.go/jetstream"

	"github.com/tobiasworkstech/truck_work/pkg/events"
)

type Consumer struct {
	js  jetstream.JetStream
	svc *Service
	log *slog.Logger
}

func NewConsumer(js jetstream.JetStream, svc *Service, log *slog.Logger) *Consumer {
	return &Consumer{js: js, svc: svc, log: log}
}

func (c *Consumer) Run(ctx context.Context) error {
	if err := c.subscribe(ctx, events.SubjectJobCompleted, "payout-svc-jobs-completed", c.applyJobCompleted); err != nil {
		return err
	}
	// jobs.assigned feeds the job→driver projection that Service.Create
	// consults so a manual payout can't name the wrong driver.
	return c.subscribe(ctx, events.SubjectJobAssigned, "payout-svc-jobs-assigned", c.applyJobAssigned)
}

func (c *Consumer) subscribe(ctx context.Context, subject, durable string, handler func(context.Context, []byte) error) error {
	cons, err := c.js.CreateOrUpdateConsumer(ctx, events.StreamJobs, jetstream.ConsumerConfig{
		Durable:       durable,
		FilterSubject: subject,
		AckPolicy:     jetstream.AckExplicitPolicy,
		DeliverPolicy: jetstream.DeliverAllPolicy,
		MaxAckPending: 64,
		AckWait:       30 * time.Second,
	})
	if err != nil {
		return fmt.Errorf("create consumer %s: %w", durable, err)
	}
	cc, err := cons.Consume(func(msg jetstream.Msg) {
		if err := handler(ctx, msg.Data()); err != nil {
			c.log.Error("handle event", "subject", subject, "err", err)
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

// applyJobCompleted / applyJobAssigned take raw envelope bytes (not a
// jetstream.Msg) so integration tests can drive them without NATS.

func (c *Consumer) applyJobCompleted(ctx context.Context, data []byte) error {
	var env events.Envelope
	if err := json.Unmarshal(data, &env); err != nil {
		return fmt.Errorf("envelope: %w", err)
	}
	ctx, span := events.StartConsumeSpan(ctx, env, "payout-svc")
	defer span.End()
	var ev events.JobCompleted
	if err := json.Unmarshal(env.Data, &ev); err != nil {
		return fmt.Errorf("payload: %w", err)
	}
	if ev.DriverID == "" {
		c.log.WarnContext(ctx, "jobs.completed missing driver_id, skipping payout", "job_id", ev.JobID)
		return nil
	}
	c.upsertJobDriver(ctx, ev.JobID, ev.DriverID)
	_, err := c.svc.CreateFromJob(ctx, ev.JobID, ev.DriverID)
	switch {
	case errors.Is(err, ErrAlreadyExists):
		c.log.DebugContext(ctx, "payout already exists for job, skipping", "job_id", ev.JobID)
		return nil
	case err != nil:
		return fmt.Errorf("create payout from job %s: %w", ev.JobID, err)
	}
	c.log.DebugContext(ctx, "payout drafted from completed job", "job_id", ev.JobID)
	return nil
}

func (c *Consumer) applyJobAssigned(ctx context.Context, data []byte) error {
	var env events.Envelope
	if err := json.Unmarshal(data, &env); err != nil {
		return fmt.Errorf("envelope: %w", err)
	}
	ctx, span := events.StartConsumeSpan(ctx, env, "payout-svc")
	defer span.End()
	var ev events.JobAssigned
	if err := json.Unmarshal(env.Data, &ev); err != nil {
		return fmt.Errorf("payload: %w", err)
	}
	jid, err := uuid.Parse(ev.JobID)
	if err != nil {
		return fmt.Errorf("invalid job_id %q: %w", ev.JobID, err)
	}
	did, err := uuid.Parse(ev.DriverID)
	if err != nil {
		return fmt.Errorf("invalid driver_id %q: %w", ev.DriverID, err)
	}
	return c.svc.repo.UpsertJobDriver(ctx, jid, did)
}

// upsertJobDriver is best-effort on the completed path — the payout
// draft is the critical side effect there; a projection miss only
// means a later manual create for this job gets ErrJobUnknown.
func (c *Consumer) upsertJobDriver(ctx context.Context, jobID, driverID string) {
	jid, err1 := uuid.Parse(jobID)
	did, err2 := uuid.Parse(driverID)
	if err1 != nil || err2 != nil {
		return
	}
	if err := c.svc.repo.UpsertJobDriver(ctx, jid, did); err != nil {
		c.log.WarnContext(ctx, "job driver projection upsert failed", "job_id", jobID, "err", err)
	}
}
