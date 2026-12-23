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
	// Reads every retained completion once more, only to record which jobs are
	// completed: the consumer above has already passed those from before that
	// was stored.
	if err := c.subscribe(ctx, events.SubjectJobCompleted, "payout-svc-jobs-completion", c.applyCompletionMark); err != nil {
		return err
	}
	// jobs.assigned feeds the job→driver projection that Service.Create
	// consults so a manual payout can't name the wrong driver.
	if err := c.subscribe(ctx, events.SubjectJobAssigned, "payout-svc-jobs-assigned", c.applyJobAssigned); err != nil {
		return err
	}
	// A cancelled job will have no job payout: its expenses are paid alone.
	if err := c.subscribe(ctx, events.SubjectJobStatusChanged, "payout-svc-jobs-cancelled", c.applyJobCancelled); err != nil {
		return err
	}
	return c.subscribe(ctx, events.SubjectJobUnassigned, "payout-svc-jobs-unassigned", c.applyJobUnassigned)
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
	jid, err := uuid.Parse(ev.JobID)
	if err != nil {
		return fmt.Errorf("invalid job_id %q: %w", ev.JobID, err)
	}
	did, err := uuid.Parse(ev.DriverID)
	if err != nil {
		return fmt.Errorf("invalid driver_id %q: %w", ev.DriverID, err)
	}
	current, err := c.svc.repo.UpsertJobDriver(ctx, jid, did, ev.Seq)
	if err != nil {
		return err
	}
	_, err = c.svc.CreateFromJob(ctx, ev.JobID, ev.DriverID)
	if err != nil && !errors.Is(err, ErrAlreadyExists) {
		return fmt.Errorf("create payout from job %s: %w", ev.JobID, err)
	}
	if !current {
		return nil
	}
	var minutes *int
	var cents *int64
	if ev.DetentionDriverMinutes > 0 {
		minutes = &ev.DetentionDriverMinutes
	}
	if ev.DetentionDriverCents > 0 {
		cents = &ev.DetentionDriverCents
	}
	if err := c.svc.SettleCompletedJob(ctx, jid, did, minutes, cents); err != nil {
		return err
	}
	c.log.DebugContext(ctx, "payout drafted from completed job", "job_id", ev.JobID)
	return nil
}

func (c *Consumer) applyCompletionMark(ctx context.Context, data []byte) error {
	var env events.Envelope
	if err := json.Unmarshal(data, &env); err != nil {
		return fmt.Errorf("envelope: %w", err)
	}
	var ev events.JobCompleted
	if err := json.Unmarshal(env.Data, &ev); err != nil {
		return fmt.Errorf("payload: %w", err)
	}
	jid, jerr := uuid.Parse(ev.JobID)
	did, derr := uuid.Parse(ev.DriverID)
	if jerr != nil || derr != nil {
		// The consumer above reports it; there is nothing to record here.
		return nil
	}
	return c.svc.repo.MarkJobCompleted(ctx, jid, did, ev.Seq)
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
	if _, err := c.svc.repo.UpsertJobDriver(ctx, jid, did, ev.Seq); err != nil {
		return err
	}
	return c.svc.settleJob(ctx, jid)
}

func (c *Consumer) applyJobUnassigned(ctx context.Context, data []byte) error {
	var env events.Envelope
	if err := json.Unmarshal(data, &env); err != nil {
		return fmt.Errorf("envelope: %w", err)
	}
	ctx, span := events.StartConsumeSpan(ctx, env, "payout-svc")
	defer span.End()
	var ev events.JobUnassigned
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
	if err := c.svc.repo.ReleaseJobDriver(ctx, jid, did, ev.Seq); err != nil {
		return err
	}
	return c.svc.settleJob(ctx, jid)
}

func (c *Consumer) applyJobCancelled(ctx context.Context, data []byte) error {
	var env events.Envelope
	if err := json.Unmarshal(data, &env); err != nil {
		return fmt.Errorf("envelope: %w", err)
	}
	var ev events.JobStatusChanged
	if err := json.Unmarshal(env.Data, &ev); err != nil {
		return fmt.Errorf("payload: %w", err)
	}
	if ev.To != "cancelled" {
		return nil
	}
	jid, err := uuid.Parse(ev.JobID)
	if err != nil {
		return fmt.Errorf("invalid job_id %q: %w", ev.JobID, err)
	}
	return c.svc.CancelJob(ctx, jid)
}
