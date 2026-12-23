package invoice

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/tobiasworkstech/truck_work/pkg/events"
	"github.com/tobiasworkstech/truck_work/pkg/payments"
)

// ErrOnHold refuses to change or pay an invoice whose ticket is disputed.
var ErrOnHold = errors.New("on hold: the customer disputed the ticket")

// openDispute is the SQL for "this invoice's job has a dispute not resolved".
const openDispute = `EXISTS (SELECT 1 FROM invoice_job_holds h
	WHERE h.job_id = invoices.job_id AND h.disputed AND NOT h.resolved)`

// applyDispute sets Disputed and OnHold. A dispute does not hold a payment
// already under way or made; it holds again if that payment fails or returns.
func (inv *Invoice) applyDispute(open bool) {
	inv.Disputed = open
	inv.OnHold = open && inv.Status != payments.StatusProcessing && inv.Status != payments.StatusPaid
}

// disputedTx must run after the invoice row is locked: a statement of its own,
// so that it sees a hold committed while this transaction waited for the lock.
func (r *Repo) disputedTx(ctx context.Context, tx pgx.Tx, inv *Invoice) error {
	var open bool
	if err := tx.QueryRow(ctx, `SELECT `+openDispute+` FROM invoices WHERE id = $1`, inv.ID).Scan(&open); err != nil {
		return fmt.Errorf("invoice hold: %w", err)
	}
	inv.applyDispute(open)
	return nil
}

// RecordDispute stores a dispute or its resolution, in either order and any
// number of times. The invoice row, if there is one, is locked first, so that
// this and a payment start happen one after the other.
func (s *Service) RecordDispute(ctx context.Context, jobID uuid.UUID, resolved bool) error {
	return s.withTx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT 1 FROM invoices WHERE job_id = $1 FOR UPDATE`, jobID); err != nil {
			return fmt.Errorf("lock invoice: %w", err)
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO invoice_job_holds AS h (job_id, disputed, resolved) VALUES ($1, $2, $3)
			ON CONFLICT (job_id) DO UPDATE SET disputed = h.disputed OR EXCLUDED.disputed,
			    resolved = h.resolved OR EXCLUDED.resolved, updated_at = now()`,
			jobID, !resolved, resolved); err != nil {
			return fmt.Errorf("record dispute: %w", err)
		}
		return nil
	})
}

// applyDisputeEvent takes a tickets.disputed or tickets.dispute_resolved
// envelope; both name the job.
func (c *Consumer) applyDisputeEvent(ctx context.Context, data []byte) error {
	var env events.Envelope
	if err := json.Unmarshal(data, &env); err != nil {
		return fmt.Errorf("envelope: %w", err)
	}
	ctx, span := events.StartConsumeSpan(ctx, env, "invoice-svc")
	defer span.End()
	var ev struct {
		JobID string `json:"job_id"`
	}
	if err := json.Unmarshal(env.Data, &ev); err != nil {
		return fmt.Errorf("payload: %w", err)
	}
	jobID, err := uuid.Parse(ev.JobID)
	if err != nil {
		return fmt.Errorf("job_id: %w", err)
	}
	return c.svc.RecordDispute(ctx, jobID, env.Type == events.SubjectDisputeResolved)
}
