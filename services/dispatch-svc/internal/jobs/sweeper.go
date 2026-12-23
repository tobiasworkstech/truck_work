package jobs

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/tobiasworkstech/truck_work/pkg/events"
)

const reasonOfferExpired = "offer_expired"

// ExpireOffers returns lapsed offers to pending and reports how many.
func (s *Service) ExpireOffers(ctx context.Context) (int, error) {
	total := 0
	for {
		n := 0
		err := s.withTx(ctx, func(tx pgx.Tx) error {
			lapsed, err := s.repo.expireOffersTx(ctx, tx)
			if err != nil {
				return err
			}
			n = len(lapsed)
			for _, o := range lapsed {
				var driverID *uuid.UUID
				ev := events.JobStatusChanged{
					JobID: o.jobID.String(), CustomerID: o.customerID.String(),
					From: string(StatusOffered), To: string(StatusPending), Reason: reasonOfferExpired,
				}
				if o.driverID != uuid.Nil {
					driverID, ev.DriverID = &o.driverID, o.driverID.String()
				}
				seq, err := s.repo.addEventTx(ctx, tx, o.jobID, "", TimelineEvent{
					From: StatusOffered, To: StatusPending, ActorRole: roleSystem,
					DriverID: driverID, Reason: reasonOfferExpired,
				})
				if err != nil {
					return err
				}
				ev.Seq = seq
				if err := s.pub.PublishWithTx(ctx, tx, events.SubjectJobStatusChanged, ev); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			return total, err
		}
		total += n
		if n < expireBatch {
			return total, nil
		}
	}
}

// sweepInterval is 30 s, or a quarter of the offer's life if that is shorter.
func sweepInterval(ttl time.Duration) time.Duration {
	return max(100*time.Millisecond, min(30*time.Second, ttl/4))
}

// RunSweeper expires offers until ctx is cancelled. It returns at once when
// offers do not expire. Safe to run in every replica.
func (s *Service) RunSweeper(ctx context.Context, log *slog.Logger) {
	if s.offerTTL <= 0 {
		return
	}
	tick := time.NewTicker(sweepInterval(s.offerTTL))
	defer tick.Stop()
	for {
		n, err := s.ExpireOffers(ctx)
		switch {
		case err != nil && !errors.Is(err, context.Canceled):
			log.Warn("expire offers", "err", err)
		case n > 0:
			log.Info("offers expired", "count", n)
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}
