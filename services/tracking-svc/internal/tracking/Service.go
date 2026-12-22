package tracking

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/tobiasworkstech/truck_work/pkg/events"
)

type Service struct {
	repo *Repo
	pool *pgxpool.Pool
	pub  *events.Publisher
}

func NewService(repo *Repo, pool *pgxpool.Pool, pub *events.Publisher) *Service {
	return &Service{repo: repo, pool: pool, pub: pub}
}

func (s *Service) withTx(ctx context.Context, fn func(tx pgx.Tx) error) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := fn(tx); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}

// GetJobAccess exposes the job-ownership projection so the HTTP layer
// can decide whether a driver/customer caller may read a job's trail.
func (s *Service) GetJobAccess(ctx context.Context, jobID uuid.UUID) (JobAccess, error) {
	return s.repo.GetJobAccess(ctx, jobID)
}

// Ping persists a GPS sample, enqueues the matching outbox envelope,
// AND runs the geofence transition detector — all inside a single
// transaction. The HTTP path doesn't block on NATS (the drainer
// publishes asynchronously) but a tx commit failure surfaces to the
// caller so the driver app can retry without leaving a row in
// location_history that has no corresponding event.
func (s *Service) Ping(ctx context.Context, loc Location) error {
	return s.withTx(ctx, func(tx pgx.Tx) error {
		if err := s.repo.InsertLocationTx(ctx, tx, loc); err != nil {
			return err
		}
		if err := s.pub.PublishWithTx(ctx, tx, events.SubjectTrackingPinged, events.TrackingPinged{
			JobID:     loc.JobID,
			DriverID:  loc.DriverID,
			Latitude:  loc.Latitude,
			Longitude: loc.Longitude,
			Accuracy:  loc.Accuracy,
			Heading:   loc.Heading,
			Speed:     loc.Speed,
			PingedAt:  loc.PingedAt,
		}); err != nil {
			return err
		}
		return s.detectGeofences(ctx, tx, loc)
	})
}

// detectGeofences finds zones the point is inside, diffs against the
// stored previous-ping zone set, and emits enter/exit events for
// each transition. Misparsed driver/job UUIDs are non-fatal — a
// tracking ping with a malformed id is already weird, but it
// shouldn't break the FSM. Same tx as the ping insert so a single
// commit covers both.
func (s *Service) detectGeofences(ctx context.Context, tx pgx.Tx, loc Location) error {
	driverID, err := uuid.Parse(loc.DriverID)
	if err != nil {
		return nil
	}
	jobID, err := uuid.Parse(loc.JobID)
	if err != nil {
		return nil
	}

	current, err := s.repo.FindContainingTx(ctx, tx, jobID, loc.Latitude, loc.Longitude)
	if err != nil {
		return err
	}
	prev, err := s.repo.GetZoneStateTx(ctx, tx, driverID, jobID)
	if err != nil {
		return err
	}
	entered, exitedIDs := diffZones(current, prev)

	for _, z := range entered {
		if err := s.pub.PublishWithTx(ctx, tx, events.SubjectGeofenceEntered, events.GeofenceEntered{
			ZoneID:    z.ID.String(),
			ZoneLabel: z.Label,
			DriverID:  loc.DriverID,
			JobID:     loc.JobID,
			Latitude:  loc.Latitude,
			Longitude: loc.Longitude,
			EnteredAt: loc.PingedAt,
		}); err != nil {
			return err
		}
	}

	// Labels for exited zones — we only have ids in prev. Look them
	// up from the geofence table so the event carries a friendly
	// name. A deleted zone (rare) yields an empty label, which the
	// downstream consumer treats as "unknown" rather than a hard
	// error.
	if len(exitedIDs) > 0 {
		labels, err := s.repo.lookupZoneLabelsTx(ctx, tx, exitedIDs)
		if err != nil {
			return err
		}
		for _, id := range exitedIDs {
			if err := s.pub.PublishWithTx(ctx, tx, events.SubjectGeofenceExited, events.GeofenceExited{
				ZoneID:    id.String(),
				ZoneLabel: labels[id],
				DriverID:  loc.DriverID,
				JobID:     loc.JobID,
				Latitude:  loc.Latitude,
				Longitude: loc.Longitude,
				ExitedAt:  loc.PingedAt,
			}); err != nil {
				return err
			}
		}
	}

	if !sameZoneSet(current, prev) {
		return s.repo.SetZoneStateTx(ctx, tx, driverID, jobID, zoneIDs(current))
	}
	return nil
}

func (s *Service) GetJobHistory(ctx context.Context, jobID string) ([]Location, error) {
	return s.repo.GetJobHistory(ctx, jobID)
}

func (s *Service) GetLatestLocations(ctx context.Context) ([]Location, error) {
	return s.repo.GetLatestLocations(ctx)
}

// CreateZone / ListZones / DeleteZone are the admin surface for
// authoring geofences. No tx — the table is reference data, no
// outbox event tied to it.
func (s *Service) CreateZone(ctx context.Context, in ZoneInput) (Zone, error) {
	return s.repo.CreateZone(ctx, in)
}

func (s *Service) ListZones(ctx context.Context) ([]Zone, error) {
	return s.repo.ListZones(ctx)
}

func (s *Service) DeleteZone(ctx context.Context, id uuid.UUID) error {
	return s.repo.DeleteZone(ctx, id)
}
