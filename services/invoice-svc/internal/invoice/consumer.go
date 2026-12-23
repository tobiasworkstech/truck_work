package invoice

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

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
	return &Consumer{js: js, svc: svc, log: log, durable: "invoice-svc-jobs-completed"}
}

func (c *Consumer) Run(ctx context.Context) error {
	cons, err := c.js.CreateOrUpdateConsumer(ctx, events.StreamJobs, jetstream.ConsumerConfig{
		Durable:       c.durable,
		FilterSubject: events.SubjectJobCompleted,
		AckPolicy:     jetstream.AckExplicitPolicy,
		DeliverPolicy: jetstream.DeliverAllPolicy,
		MaxAckPending: 64,
		AckWait:       30 * time.Second,
	})
	if err != nil {
		return fmt.Errorf("create consumer: %w", err)
	}

	cc, err := cons.Consume(func(msg jetstream.Msg) {
		if err := c.handle(ctx, msg); err != nil {
			c.log.Error("handle jobs.completed", "err", err)
			_ = msg.Nak()
			return
		}
		_ = msg.Ack()
	})
	if err != nil {
		return fmt.Errorf("consume: %w", err)
	}
	c.log.Info("subscribed", "subject", events.SubjectJobCompleted, "durable", c.durable)

	disputes, err := c.js.CreateOrUpdateConsumer(ctx, events.StreamTickets, jetstream.ConsumerConfig{
		Durable:        "invoice-svc-disputes",
		FilterSubjects: []string{events.SubjectTicketDisputed, events.SubjectDisputeResolved},
		AckPolicy:      jetstream.AckExplicitPolicy,
		DeliverPolicy:  jetstream.DeliverAllPolicy,
		MaxAckPending:  64,
		AckWait:        30 * time.Second,
	})
	if err != nil {
		cc.Stop()
		return fmt.Errorf("create consumer: %w", err)
	}
	cd, err := disputes.Consume(func(msg jetstream.Msg) {
		if err := c.applyDisputeEvent(ctx, msg.Data()); err != nil {
			c.log.Error("handle ticket dispute", "err", err)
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
		cd.Stop()
	}()
	return nil
}

func (c *Consumer) handle(ctx context.Context, msg jetstream.Msg) error {
	var env events.Envelope
	if err := json.Unmarshal(msg.Data(), &env); err != nil {
		return fmt.Errorf("envelope: %w", err)
	}
	ctx, span := events.StartConsumeSpan(ctx, env, "invoice-svc")
	defer span.End()
	var ev events.JobCompleted
	if err := json.Unmarshal(env.Data, &ev); err != nil {
		return fmt.Errorf("payload: %w", err)
	}
	if ev.CustomerID == "" {
		c.log.WarnContext(ctx, "jobs.completed missing customer_id, skipping", "job_id", ev.JobID)
		return nil
	}
	_, err := c.svc.CreateFromJob(ctx, ev.JobID, ev.CustomerID)
	if err != nil {
		return fmt.Errorf("create invoice from job %s: %w", ev.JobID, err)
	}
	if err := c.svc.SuggestDetention(ctx, ev.JobID, ev.DetentionMinutes, ev.DetentionCustomerCents); err != nil {
		return err
	}
	c.log.DebugContext(ctx, "invoice drafted from completed job", "job_id", ev.JobID)
	return nil
}
