package tickets

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// applyAssignmentTx records who has the job (nil: nobody) unless a newer event
// already has, and returns the driver now on record. The row stays locked, so
// events for one job apply one at a time.
func (r *Repo) applyAssignmentTx(ctx context.Context, tx pgx.Tx, jobID uuid.UUID, driverID *uuid.UUID, seq int64) (*uuid.UUID, error) {
	if _, err := tx.Exec(ctx, `
		INSERT INTO ticket_job_assignments AS a (job_id, driver_id, seq) VALUES ($1, $2, $3)
		ON CONFLICT (job_id) DO UPDATE SET driver_id = EXCLUDED.driver_id, seq = EXCLUDED.seq, updated_at = now()
		WHERE EXCLUDED.seq >= a.seq
	`, jobID, driverID, seq); err != nil {
		return nil, fmt.Errorf("record assignment: %w", err)
	}
	var current *uuid.UUID
	if err := tx.QueryRow(ctx,
		`SELECT driver_id FROM ticket_job_assignments WHERE job_id = $1 FOR UPDATE`, jobID,
	).Scan(&current); err != nil {
		return nil, fmt.Errorf("read assignment: %w", err)
	}
	return current, nil
}

// syncTicketTx makes the job's ticket follow the assignment. An open ticket
// moves to the new driver. A completed one stays with whoever completed it,
// and anyone else's job being reassigned only ends their access.
func (r *Repo) syncTicketTx(ctx context.Context, tx pgx.Tx, jobID uuid.UUID) error {
	if _, err := tx.Exec(ctx, `
		UPDATE tickets t SET
			driver_id = CASE WHEN t.status <> 'completed' AND a.driver_id IS NOT NULL THEN a.driver_id ELSE t.driver_id END,
			driver_released = a.driver_id IS NULL OR (t.status = 'completed' AND a.driver_id <> t.driver_id),
			updated_at = now()
		FROM ticket_job_assignments a
		WHERE t.job_id = $1 AND a.job_id = t.job_id
		  AND (a.driver_id IS DISTINCT FROM t.driver_id OR t.driver_released)
	`, jobID); err != nil {
		return fmt.Errorf("move ticket: %w", err)
	}
	return nil
}

// Unassign ends the current driver's access to the job's ticket.
func (s *Service) Unassign(ctx context.Context, jobID uuid.UUID, seq int64) error {
	return s.withTx(ctx, func(tx pgx.Tx) error {
		if _, err := s.repo.applyAssignmentTx(ctx, tx, jobID, nil, seq); err != nil {
			return err
		}
		return s.repo.syncTicketTx(ctx, tx, jobID)
	})
}
