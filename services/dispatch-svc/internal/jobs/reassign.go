package jobs

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/tobiasworkstech/truck_work/pkg/audit"
	"github.com/tobiasworkstech/truck_work/pkg/events"
)

const reasonReassigned = "reassigned"

var (
	ErrSameDriver    = errors.New("job already belongs to this driver")
	ErrUnknownDriver = errors.New("unknown driver")
)

// underWay reports whether a job has been accepted and is not finished: the
// only states a job can be taken from its driver and offered to another.
func underWay(s Status) bool {
	switch s {
	case StatusAccepted, StatusEnRoute, StatusOnSite, StatusEnRouteDropoff:
		return true
	}
	return false
}

// Reassign takes a job under way from its driver and offers it to another.
// Ticket, tracking and payout drop the old driver on jobs.unassigned and move
// to the new one on the jobs.assigned their acceptance publishes.
func (s *Service) Reassign(ctx context.Context, id, driverID uuid.UUID, reason string) (Assignment, error) {
	var out Assignment
	err := s.withTx(ctx, func(tx pgx.Tx) error {
		cur, _, err := s.repo.lockJob(ctx, tx, id)
		if err != nil {
			return err
		}
		if !underWay(cur.Status) || cur.DriverID == nil {
			return ErrInvalidTransition
		}
		previous := *cur.DriverID
		if previous == driverID {
			return ErrSameDriver
		}
		j, err := s.repo.offerTx(ctx, tx, id, driverID, s.offerTTL)
		if err != nil {
			return err
		}
		out.Job = j
		if out.Warnings, err = s.repo.driverWarnings(ctx, tx, driverID, id); err != nil {
			return err
		}
		if err := s.audit.WriteTx(ctx, tx, audit.Entry{
			Action: "job.reassign", Resource: "job",
			ResourceID: j.ID, Before: cur, After: j,
			Metadata: map[string]any{"reason": reason},
		}); err != nil {
			return err
		}
		seq, err := s.record(ctx, tx, j.ID, cur.Status, StatusOffered, &driverID,
			Why{Reason: reasonReassigned, Note: reason})
		if err != nil {
			return err
		}
		if err := s.pub.PublishWithTx(ctx, tx, events.SubjectJobUnassigned, events.JobUnassigned{
			JobID: j.ID.String(), DriverID: previous.String(), Seq: seq,
		}); err != nil {
			return err
		}
		if err := s.pub.PublishWithTx(ctx, tx, events.SubjectJobStatusChanged, events.JobStatusChanged{
			JobID: j.ID.String(), CustomerID: j.CustomerID.String(), DriverID: driverID.String(),
			From: string(cur.Status), To: string(StatusOffered), Reason: reasonReassigned, Seq: seq,
		}); err != nil {
			return err
		}
		return s.publishOfferTx(ctx, tx, j, driverID)
	})
	if err != nil {
		return Assignment{}, err
	}
	return out, nil
}

// refreshOrderTx closes an open order once no load is left to do: completed
// when at least one load was done, cancelled when every load was cancelled. The
// caller holds its job row, so jobs are always locked before their order.
func (r *Repo) refreshOrderTx(ctx context.Context, tx pgx.Tx, orderID uuid.UUID) error {
	// Lock first: the count must be a later statement, so that it sees loads
	// finished by a transaction this one waited for.
	if _, err := tx.Exec(ctx, `SELECT 1 FROM orders WHERE id = $1 FOR UPDATE`, orderID); err != nil {
		return fmt.Errorf("lock order: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE orders SET updated_at = now(), status = CASE
		    WHEN EXISTS (SELECT 1 FROM jobs WHERE order_id = $1 AND status = 'completed')
		    THEN 'completed' ELSE 'cancelled' END
		WHERE id = $1 AND status = 'open'
		  AND NOT EXISTS (SELECT 1 FROM jobs WHERE order_id = $1 AND status NOT IN ('completed','cancelled'))
	`, orderID); err != nil {
		return fmt.Errorf("refresh order: %w", err)
	}
	return nil
}

// CancelInTx cancels a job in the caller's transaction, as part of cancelling
// its order.
func (s *Service) CancelInTx(ctx context.Context, tx pgx.Tx, id uuid.UUID, why Why) error {
	from, j, err := s.repo.UpdateStatusTx(ctx, tx, id, StatusCancelled, nil)
	if err != nil || from == StatusCancelled {
		return err
	}
	_, err = s.statusChangedTx(ctx, tx, j, from, StatusCancelled, why)
	return err
}
