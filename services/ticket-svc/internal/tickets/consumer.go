package tickets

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

type Consumer struct {
	js      jetstream.JetStream
	svc     *Service
	log     *slog.Logger
	durable string
}

func NewConsumer(js jetstream.JetStream, svc *Service, log *slog.Logger) *Consumer {
	return &Consumer{js: js, svc: svc, log: log, durable: "ticket-svc-jobs-assigned"}
}

func (c *Consumer) Run(ctx context.Context) error {
	cons, err := c.js.CreateOrUpdateConsumer(ctx, events.StreamJobs, jetstream.ConsumerConfig{
		Durable:       c.durable,
		FilterSubject: events.SubjectJobAssigned,
		AckPolicy:     jetstream.AckExplicitPolicy,
		DeliverPolicy: jetstream.DeliverAllPolicy,
		MaxAckPending: 64,
		AckWait:       30 * time.Second,
	})
	if err != nil {
		return fmt.Errorf("consumer: %w", err)
	}

	cc, err := cons.Consume(func(msg jetstream.Msg) {
		if err := c.handle(ctx, msg); err != nil {
			c.log.Error("handle jobs.assigned", "err", err)
			_ = msg.Nak()
			return
		}
		_ = msg.Ack()
	})
	if err != nil {
		return fmt.Errorf("consume: %w", err)
	}
	c.log.Info("subscribed", "subject", events.SubjectJobAssigned, "durable", c.durable)

	gone, err := c.js.CreateOrUpdateConsumer(ctx, events.StreamJobs, jetstream.ConsumerConfig{
		Durable:       "ticket-svc-jobs-unassigned",
		FilterSubject: events.SubjectJobUnassigned,
		AckPolicy:     jetstream.AckExplicitPolicy,
		DeliverPolicy: jetstream.DeliverAllPolicy,
		MaxAckPending: 64,
		AckWait:       30 * time.Second,
	})
	if err != nil {
		cc.Stop()
		return fmt.Errorf("consumer: %w", err)
	}
	cg, err := gone.Consume(func(msg jetstream.Msg) {
		if err := c.applyUnassigned(ctx, msg.Data()); err != nil {
			c.log.Error("handle jobs.unassigned", "err", err)
			_ = msg.Nak()
			return
		}
		_ = msg.Ack()
	})
	if err != nil {
		cc.Stop()
		return fmt.Errorf("consume: %w", err)
	}

	go func() {
		<-ctx.Done()
		cc.Stop()
		cg.Stop()
	}()
	return nil
}

func (c *Consumer) applyUnassigned(ctx context.Context, data []byte) error {
	var env events.Envelope
	if err := json.Unmarshal(data, &env); err != nil {
		return fmt.Errorf("envelope: %w", err)
	}
	ctx, span := events.StartConsumeSpan(ctx, env, "ticket-svc")
	defer span.End()
	var ev events.JobUnassigned
	if err := json.Unmarshal(env.Data, &ev); err != nil {
		return fmt.Errorf("payload: %w", err)
	}
	jobID, err := uuid.Parse(ev.JobID)
	if err != nil {
		return fmt.Errorf("job_id: %w", err)
	}
	return c.svc.Unassign(ctx, jobID, ev.Seq)
}

func (c *Consumer) handle(ctx context.Context, msg jetstream.Msg) error {
	var env events.Envelope
	if err := json.Unmarshal(msg.Data(), &env); err != nil {
		return fmt.Errorf("envelope: %w", err)
	}
	ctx, span := events.StartConsumeSpan(ctx, env, "ticket-svc")
	defer span.End()
	var ev events.JobAssigned
	if err := json.Unmarshal(env.Data, &ev); err != nil {
		return fmt.Errorf("payload: %w", err)
	}
	jobID, err := uuid.Parse(ev.JobID)
	if err != nil {
		return fmt.Errorf("job_id: %w", err)
	}
	driverID, err := uuid.Parse(ev.DriverID)
	if err != nil {
		return fmt.Errorf("driver_id: %w", err)
	}
	// CustomerID is optional on the event for backward compat with any pre-0.x
	// payloads still queued — log and continue when absent so tickets still
	// get created (customer ownership check will reject customer access until
	// a re-fetch from dispatch-svc backfills the column).
	var customerID *uuid.UUID
	if ev.CustomerID != "" {
		cid, perr := uuid.Parse(ev.CustomerID)
		if perr != nil {
			c.log.WarnContext(ctx, "invalid customer_id in event", "job_id", jobID, "err", perr)
		} else {
			customerID = &cid
		}
	}
	var route *RouteEstimate
	if ev.PickupLat != nil && ev.PickupLng != nil && ev.DropoffLat != nil && ev.DropoffLng != nil {
		route, err = c.svc.EstimateRouteForAssignedJob(
			ctx,
			ev.DriverID,
			Coordinate{Lat: *ev.PickupLat, Lng: *ev.PickupLng},
			Coordinate{Lat: *ev.DropoffLat, Lng: *ev.DropoffLng},
		)
		if err != nil {
			c.log.WarnContext(ctx, "route estimate failed", "job_id", jobID, "err", err)
		}
	}
	t, created, err := c.svc.EnsureForAssignedJob(ctx, jobID, driverID, customerID, route, ev.Seq)
	if err != nil {
		return err
	}
	if created {
		c.log.InfoContext(ctx, "ticket created from job", "ticket_id", t.ID, "job_id", jobID)
	} else {
		c.log.DebugContext(ctx, "ticket already exists for job", "job_id", jobID)
	}
	return nil
}
