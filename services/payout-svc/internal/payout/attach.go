package payout

// Which payout pays an approved expense. Everything here runs in the caller's
// transaction and only ever touches payouts that are draft or pending, locked
// FOR UPDATE: the same lock that fixes the amount when a payment starts.

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

const (
	KindJob      = "job"
	KindExpenses = "expenses"
)

// lockJob serialises the changes to one job's payouts and expenses.
func lockJob(ctx context.Context, tx pgx.Tx, jobID uuid.UUID) error {
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('payout-job:' || $1::text, 0))`, jobID); err != nil {
		return fmt.Errorf("lock job: %w", err)
	}
	return nil
}

// jobState is what the projection knows about a job, for one driver.
type jobState struct {
	// gone: the job was taken from this driver.
	gone bool
	// underWay: the driver has it and it is neither completed nor cancelled.
	underWay  bool
	cancelled bool
}

func readJobState(ctx context.Context, tx pgx.Tx, jobID, driverID uuid.UUID) (jobState, error) {
	var st jobState
	var holder *uuid.UUID
	var released, completed *bool
	err := tx.QueryRow(ctx, `
		SELECT d.driver_id, d.released, d.completed,
		       EXISTS (SELECT 1 FROM payout_cancelled_jobs c WHERE c.job_id = $1)
		FROM (SELECT 1) one LEFT JOIN payout_job_drivers d ON d.job_id = $1`, jobID).
		Scan(&holder, &released, &completed, &st.cancelled)
	if err != nil {
		return st, fmt.Errorf("job state: %w", err)
	}
	if holder == nil {
		return st, nil
	}
	st.gone = *released || *holder != driverID
	st.cancelled = st.cancelled && !*completed
	st.underWay = !st.gone && !*completed && !st.cancelled
	return st, nil
}

type jobPayout struct {
	id, driverID uuid.UUID
	kind, status string
}

// lockJobPayouts locks every payout of a job.
func lockJobPayouts(ctx context.Context, tx pgx.Tx, jobID uuid.UUID) ([]jobPayout, error) {
	rows, err := tx.Query(ctx, `SELECT id, driver_id, kind, status FROM payouts WHERE job_id = $1 ORDER BY id FOR UPDATE`, jobID)
	if err != nil {
		return nil, fmt.Errorf("lock job payouts: %w", err)
	}
	defer rows.Close()
	var out []jobPayout
	for rows.Next() {
		var p jobPayout
		if err := rows.Scan(&p.id, &p.driverID, &p.kind, &p.status); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func open(status string) bool { return status == StatusDraft || status == StatusPending }

type placement int

const (
	placeJobPayout placement = iota
	// placeWait: the job's payout does not exist yet and will take it.
	placeWait
	// placeSeparate: an expenses payout of its own.
	placeSeparate
	// placeSent: the driver's job payout has been sent. Approval is refused;
	// an expense already approved goes to a separate payout.
	placeSent
)

// decide says where a driver's approved expense for a job belongs. jp is the
// job's payout if it is this driver's, nil otherwise; drafted says whether the
// job has a payout at all.
func decide(st jobState, jp *jobPayout, drafted bool) placement {
	switch {
	case st.gone || st.cancelled:
		return placeSeparate
	case jp != nil && open(jp.status):
		return placeJobPayout
	case jp != nil && jp.status != StatusCancelled:
		return placeSent
	// Not only while under way: the completion marks the job before it drafts
	// the payout.
	case jp == nil && (st.underWay || !drafted):
		return placeWait
	}
	return placeSeparate
}

func driverJobPayout(payouts []jobPayout, driverID uuid.UUID) *jobPayout {
	for i := range payouts {
		if payouts[i].kind == KindJob && payouts[i].driverID == driverID {
			return &payouts[i]
		}
	}
	return nil
}

func hasJobPayout(payouts []jobPayout) bool {
	return slices.ContainsFunc(payouts, func(p jobPayout) bool { return p.kind == KindJob })
}

// settleExpenses brings a job's approved expenses to the payouts that should
// pay them. It is safe to repeat, and every change to who has the job, or to
// its payouts, is followed by it.
func settleExpenses(ctx context.Context, tx pgx.Tx, jobID uuid.UUID) error {
	payouts, err := lockJobPayouts(ctx, tx, jobID)
	if err != nil {
		return err
	}
	// Take back what an unsent job payout may no longer pay.
	if _, err := tx.Exec(ctx, `
		UPDATE expenses e SET payout_id = NULL
		FROM payouts p
		WHERE e.payout_id = p.id AND p.job_id = $1 AND p.kind = 'job' AND p.status IN ('draft','pending')
		  AND (p.driver_id <> e.driver_id
		       OR EXISTS (SELECT 1 FROM payout_job_drivers d WHERE d.job_id = $1
		                  AND (d.released OR d.driver_id <> e.driver_id))
		       OR (EXISTS (SELECT 1 FROM payout_cancelled_jobs c WHERE c.job_id = $1)
		           AND NOT EXISTS (SELECT 1 FROM payout_job_drivers d WHERE d.job_id = $1 AND d.completed)))`,
		jobID); err != nil {
		return fmt.Errorf("detach expenses: %w", err)
	}
	rows, err := tx.Query(ctx, `SELECT DISTINCT driver_id FROM expenses
		WHERE job_id = $1 AND status = 'approved' AND payout_id IS NULL`, jobID)
	if err != nil {
		return fmt.Errorf("unplaced expenses: %w", err)
	}
	drivers, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return fmt.Errorf("unplaced expenses: %w", err)
	}
	for _, driverID := range drivers {
		st, err := readJobState(ctx, tx, jobID, driverID)
		if err != nil {
			return err
		}
		jp := driverJobPayout(payouts, driverID)
		var target uuid.UUID
		switch decide(st, jp, hasJobPayout(payouts)) {
		case placeWait:
			continue
		case placeJobPayout:
			target = jp.id
		default:
			if target, err = expensesPayout(ctx, tx, jobID, driverID); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `UPDATE expenses SET payout_id = $3
			WHERE job_id = $1 AND driver_id = $2 AND status = 'approved' AND payout_id IS NULL`,
			jobID, driverID, target); err != nil {
			return fmt.Errorf("attach expenses: %w", err)
		}
		if _, err := tx.Exec(ctx, `UPDATE payouts SET updated_at = now() WHERE id = $1`, target); err != nil {
			return fmt.Errorf("touch payout: %w", err)
		}
	}
	return nil
}

// expensesPayout returns the driver's unsent expenses payout for the job,
// making one if there is none.
func expensesPayout(ctx context.Context, tx pgx.Tx, jobID, driverID uuid.UUID) (uuid.UUID, error) {
	var id uuid.UUID
	err := tx.QueryRow(ctx, `SELECT id FROM payouts
		WHERE job_id = $1 AND driver_id = $2 AND kind = 'expenses' AND status IN ('draft','pending')
		ORDER BY created_at, id LIMIT 1 FOR UPDATE`, jobID, driverID).Scan(&id)
	if err == nil {
		return id, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, fmt.Errorf("find expenses payout: %w", err)
	}
	id = uuid.New()
	if _, err := tx.Exec(ctx, `INSERT INTO payouts (id, driver_id, job_id, amount, status, kind)
		VALUES ($1, $2, $3, 0, 'pending', 'expenses')`, id, driverID, jobID); err != nil {
		return uuid.Nil, fmt.Errorf("create expenses payout: %w", err)
	}
	return id, nil
}

// settleJob is settleExpenses in a transaction of its own.
func (s *Service) settleJob(ctx context.Context, jobID uuid.UUID) error {
	return s.withTx(ctx, func(tx pgx.Tx) error {
		if err := lockJob(ctx, tx, jobID); err != nil {
			return err
		}
		return settleExpenses(ctx, tx, jobID)
	})
}

// CancelJob records that a job will not be completed, so its approved expenses
// are paid on their own.
func (s *Service) CancelJob(ctx context.Context, jobID uuid.UUID) error {
	return s.withTx(ctx, func(tx pgx.Tx) error {
		if err := lockJob(ctx, tx, jobID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO payout_cancelled_jobs (job_id) VALUES ($1) ON CONFLICT DO NOTHING`, jobID); err != nil {
			return fmt.Errorf("record cancellation: %w", err)
		}
		return settleExpenses(ctx, tx, jobID)
	})
}
