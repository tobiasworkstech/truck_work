package tracking

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var ErrJobAccessNotFound = errors.New("job access mapping not found")

// JobAccess is the per-job ownership projection maintained from the
// JOBS stream — who may read this job's GPS trail besides staff.
type JobAccess struct {
	JobID      uuid.UUID
	CustomerID *uuid.UUID
	DriverID   *uuid.UUID

	// What an arrival estimate needs. Status is "" until an event sets it.
	Status     string
	PickupLat  *float64
	PickupLng  *float64
	DropoffLat *float64
	DropoffLng *float64
	// Seq orders the assignment facts of one job.
	Seq int64
}

type Location struct {
	ID        string
	JobID     string
	DriverID  string
	Latitude  float64
	Longitude float64
	Accuracy  float64
	Heading   float64
	Speed     float64
	PingedAt  time.Time
	CreatedAt time.Time
}

type Repo struct {
	pool *pgxpool.Pool
}

func NewRepo(pool *pgxpool.Pool) *Repo {
	return &Repo{pool: pool}
}

// InsertLocationTx inserts a GPS ping using the caller's transaction
// so the data row and the `tracking.pinged` outbox envelope commit
// atomically.
func (r *Repo) InsertLocationTx(ctx context.Context, tx pgx.Tx, loc Location) error {
	q := `
		INSERT INTO location_history
			(job_id, driver_id, geom, accuracy, heading, speed, pinged_at)
		VALUES
			($1, $2, ST_SetSRID(ST_MakePoint($3, $4), 4326), $5, $6, $7, $8)
	`
	_, err := tx.Exec(ctx, q,
		loc.JobID,
		loc.DriverID,
		loc.Longitude, // PostGIS MakePoint takes lon, lat
		loc.Latitude,
		loc.Accuracy,
		loc.Heading,
		loc.Speed,
		loc.PingedAt,
	)
	if err != nil {
		return fmt.Errorf("insert location: %w", err)
	}
	return nil
}

// GetJobHistory returns all pings for a job, ordered by time.
func (r *Repo) GetJobHistory(ctx context.Context, jobID string) ([]Location, error) {
	q := `
		SELECT 
			id, job_id, driver_id, ST_Y(geom::geometry) as lat, ST_X(geom::geometry) as lon, 
			accuracy, heading, speed, pinged_at, created_at
		FROM location_history
		WHERE job_id = $1
		ORDER BY pinged_at ASC
	`
	rows, err := r.pool.Query(ctx, q, jobID)
	if err != nil {
		return nil, fmt.Errorf("query history: %w", err)
	}
	defer rows.Close()

	var locs []Location
	for rows.Next() {
		var l Location
		if err := rows.Scan(
			&l.ID, &l.JobID, &l.DriverID, &l.Latitude, &l.Longitude,
			&l.Accuracy, &l.Heading, &l.Speed, &l.PingedAt, &l.CreatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan history: %w", err)
		}
		locs = append(locs, l)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("rows err: %w", err)
	}
	return locs, nil
}

// UpsertJobAccess merges ownership facts as they arrive: jobs.created
// brings the customer, jobs.assigned the driver and the places (possibly
// repeatedly on reassignment). COALESCE keeps whatever the incoming event
// does not carry. A driver is taken only from an event at least as new as the
// last one applied, so a late or redelivered one cannot bring an old driver
// back.
func (r *Repo) UpsertJobAccess(ctx context.Context, a JobAccess) error {
	q := `
		INSERT INTO tracking_job_access AS t (job_id, customer_id, driver_id, assign_seq,
			pickup_lat, pickup_lng, dropoff_lat, dropoff_lng, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, now())
		ON CONFLICT (job_id) DO UPDATE SET
			customer_id = COALESCE(EXCLUDED.customer_id, t.customer_id),
			driver_id   = CASE WHEN EXCLUDED.driver_id IS NOT NULL AND EXCLUDED.assign_seq >= t.assign_seq
			                   THEN EXCLUDED.driver_id ELSE t.driver_id END,
			assign_seq  = GREATEST(t.assign_seq, EXCLUDED.assign_seq),
			pickup_lat  = COALESCE(EXCLUDED.pickup_lat, t.pickup_lat),
			pickup_lng  = COALESCE(EXCLUDED.pickup_lng, t.pickup_lng),
			dropoff_lat = COALESCE(EXCLUDED.dropoff_lat, t.dropoff_lat),
			dropoff_lng = COALESCE(EXCLUDED.dropoff_lng, t.dropoff_lng),
			updated_at  = now()
	`
	if _, err := r.pool.Exec(ctx, q, a.JobID, a.CustomerID, a.DriverID, a.Seq,
		a.PickupLat, a.PickupLng, a.DropoffLat, a.DropoffLng); err != nil {
		return fmt.Errorf("upsert job access: %w", err)
	}
	return nil
}

// RevokeDriver takes the job away from its driver, unless a newer assignment
// has already been applied. The row is created if the event came first.
func (r *Repo) RevokeDriver(ctx context.Context, jobID uuid.UUID, seq int64) error {
	_, err := r.pool.Exec(ctx, `
		INSERT INTO tracking_job_access AS t (job_id, assign_seq, updated_at)
		VALUES ($1, $2, now())
		ON CONFLICT (job_id) DO UPDATE SET driver_id = NULL, assign_seq = EXCLUDED.assign_seq, updated_at = now()
		WHERE EXCLUDED.assign_seq >= t.assign_seq
	`, jobID, seq)
	if err != nil {
		return fmt.Errorf("revoke job access: %w", err)
	}
	return nil
}

// SetJobStatus records a job's status, newest event wins.
func (r *Repo) SetJobStatus(ctx context.Context, jobID uuid.UUID, status string, seq int64) error {
	_, err := r.pool.Exec(ctx, `
		INSERT INTO tracking_job_access AS t (job_id, status, status_seq, updated_at)
		VALUES ($1, $2, $3, now())
		ON CONFLICT (job_id) DO UPDATE SET status = EXCLUDED.status, status_seq = EXCLUDED.status_seq, updated_at = now()
		WHERE EXCLUDED.status_seq >= t.status_seq
	`, jobID, status, seq)
	if err != nil {
		return fmt.Errorf("set job status: %w", err)
	}
	return nil
}

func (r *Repo) GetJobAccess(ctx context.Context, jobID uuid.UUID) (JobAccess, error) {
	var a JobAccess
	err := r.pool.QueryRow(ctx,
		`SELECT job_id, customer_id, driver_id, COALESCE(status, ''),
			pickup_lat, pickup_lng, dropoff_lat, dropoff_lng, assign_seq
		 FROM tracking_job_access WHERE job_id = $1`, jobID,
	).Scan(&a.JobID, &a.CustomerID, &a.DriverID, &a.Status,
		&a.PickupLat, &a.PickupLng, &a.DropoffLat, &a.DropoffLng, &a.Seq)
	if errors.Is(err, pgx.ErrNoRows) {
		return a, ErrJobAccessNotFound
	}
	if err != nil {
		return a, fmt.Errorf("get job access: %w", err)
	}
	return a, nil
}

// LastPosition is the driver's newest ping on the job.
func (r *Repo) LastPosition(ctx context.Context, jobID, driverID uuid.UUID) (lat, lng float64, at time.Time, found bool, err error) {
	err = r.pool.QueryRow(ctx, `
		SELECT ST_Y(geom::geometry), ST_X(geom::geometry), pinged_at FROM location_history
		WHERE job_id = $1 AND driver_id = $2 ORDER BY pinged_at DESC LIMIT 1
	`, jobID, driverID).Scan(&lat, &lng, &at)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, 0, at, false, nil
	}
	if err != nil {
		return 0, 0, at, false, fmt.Errorf("last position: %w", err)
	}
	return lat, lng, at, true, nil
}

// GetLatestLocations returns the most recent location for each active driver
// This query might need optimization later, but works for MVP.
func (r *Repo) GetLatestLocations(ctx context.Context) ([]Location, error) {
	q := `
		SELECT DISTINCT ON (driver_id)
			id, job_id, driver_id, ST_Y(geom::geometry) as lat, ST_X(geom::geometry) as lon, 
			accuracy, heading, speed, pinged_at, created_at
		FROM location_history
		ORDER BY driver_id, pinged_at DESC
	`
	rows, err := r.pool.Query(ctx, q)
	if err != nil {
		return nil, fmt.Errorf("query latest: %w", err)
	}
	defer rows.Close()

	var locs []Location
	for rows.Next() {
		var l Location
		if err := rows.Scan(
			&l.ID, &l.JobID, &l.DriverID, &l.Latitude, &l.Longitude,
			&l.Accuracy, &l.Heading, &l.Speed, &l.PingedAt, &l.CreatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan latest: %w", err)
		}
		locs = append(locs, l)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("rows err latest: %w", err)
	}
	return locs, nil
}
