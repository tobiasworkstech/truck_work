package payout

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/tobiasworkstech/truck_work/pkg/payments"
)

// PaymentOptions configure the engine that pays payouts: the company pays the
// driver.
func PaymentOptions(cfg payments.Config) payments.Options {
	return payments.Options{
		Kind:          "payout",
		Table:         "payout_payments",
		EventsTable:   "payout_payment_events",
		ToParty:       true,
		PollInterval:  cfg.PollInterval,
		WebhookSecret: cfg.WebhookSecret,
	}
}

// PaymentSubject adapts payouts to payments.Engine.
type PaymentSubject struct{ svc *Service }

func NewPaymentSubject(svc *Service) PaymentSubject { return PaymentSubject{svc: svc} }

func (s PaymentSubject) Lock(ctx context.Context, tx pgx.Tx, id uuid.UUID) (payments.Record, error) {
	p, err := s.svc.repo.GetForUpdateTx(ctx, tx, id)
	if err != nil {
		return payments.Record{}, err
	}
	// Amount plus approved expenses, read after the lock: this fixes what a
	// payment started under this lock transfers.
	return payments.Record{Status: p.Status, Amount: float64(p.TotalCents) / 100, PartyID: p.DriverID.String()}, nil
}

// CanStart refuses a payout whose job was taken from its driver or is not
// completed yet. The share lock keeps the assignment still until the intent is
// committed.
func (s PaymentSubject) CanStart(ctx context.Context, tx pgx.Tx, id uuid.UUID) error {
	p, err := s.svc.repo.GetForUpdateTx(ctx, tx, id)
	if err != nil {
		return err
	}
	// An expenses payout stays with its driver whatever happens to the job.
	if p.Kind == KindExpenses {
		return nil
	}
	if p.JobID != nil {
		if _, err := tx.Exec(ctx, `SELECT 1 FROM payout_job_drivers WHERE job_id = $1 FOR SHARE`, *p.JobID); err != nil {
			return fmt.Errorf("lock job driver: %w", err)
		}
	}
	moved, err := s.svc.repo.reassigned(ctx, tx, p)
	if err != nil {
		return err
	}
	if moved {
		return ErrReassigned
	}
	if p.JobID == nil {
		return nil
	}
	var completed bool
	err = tx.QueryRow(ctx,
		`SELECT completed FROM payout_job_drivers WHERE job_id = $1`, *p.JobID).Scan(&completed)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("job completion: %w", err)
	}
	if !completed {
		return ErrJobNotCompleted
	}
	return nil
}

func (s PaymentSubject) SetStatus(ctx context.Context, tx pgx.Tx, id uuid.UUID, status string) error {
	_, err := tx.Exec(ctx, `
		UPDATE payouts SET status = $2, updated_at = now(),
		       paid_at = CASE WHEN $2 = 'paid' THEN now() END
		WHERE id = $1`, id, status)
	return err
}

// Paid publishes payouts.paid in the transaction that settles.
func (s PaymentSubject) Paid(ctx context.Context, tx pgx.Tx, id uuid.UUID, _ int64) error {
	p, err := s.svc.repo.GetForUpdateTx(ctx, tx, id)
	if err != nil {
		return err
	}
	return s.svc.publishPaid(ctx, tx, p)
}

// Released moves a payout that is unpaid again to the driver who completed the
// job, if that is someone else: while the money was under way it could not
// move. Expenses of the driver it leaves get a payout of their own.
func (s PaymentSubject) Released(ctx context.Context, tx pgx.Tx, id uuid.UUID) error {
	var jobID *uuid.UUID
	if err := tx.QueryRow(ctx, `SELECT job_id FROM payouts WHERE id = $1`, id).Scan(&jobID); err != nil {
		return fmt.Errorf("released payout: %w", err)
	}
	if jobID == nil {
		return nil
	}
	if _, err := tx.Exec(ctx, `
		UPDATE payouts p SET driver_id = d.driver_id, status = 'draft', updated_at = now(),
		       detention_minutes = NULL, detention_suggested_cents = NULL
		FROM payout_job_drivers d
		WHERE p.id = $1 AND p.kind = 'job' AND d.job_id = p.job_id AND d.completed AND NOT d.released
		  AND d.driver_id <> p.driver_id AND p.status IN ('draft','pending')`, id); err != nil {
		return fmt.Errorf("move released payout: %w", err)
	}
	// No job lock here: this transaction holds a payout row, which the holder
	// of the job lock may be waiting for.
	return settleExpenses(ctx, tx, *jobID)
}

// awaiting returns the payouts among payouts whose job is not known to be
// completed by their driver.
func (r *Repo) awaiting(ctx context.Context, payouts []*Payout) (map[uuid.UUID]bool, error) {
	ids := make([]uuid.UUID, len(payouts))
	for i, p := range payouts {
		ids[i] = p.ID
	}
	rows, err := r.pool.Query(ctx, `
		SELECT p.id FROM payouts p LEFT JOIN payout_job_drivers d ON d.job_id = p.job_id
		WHERE p.id = ANY($1) AND p.job_id IS NOT NULL AND p.kind = 'job'
		  AND NOT COALESCE(d.completed AND NOT d.released AND d.driver_id = p.driver_id, false)`, ids)
	if err != nil {
		return nil, fmt.Errorf("payouts awaiting completion: %w", err)
	}
	found, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return nil, fmt.Errorf("payouts awaiting completion: %w", err)
	}
	out := make(map[uuid.UUID]bool, len(found))
	for _, id := range found {
		out[id] = true
	}
	return out, nil
}
