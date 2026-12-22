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
// brings the customer, jobs.assigned the driver (possibly repeatedly on
// reassignment). COALESCE keeps whichever side the incoming event
// doesn't carry, so event ordering and redelivery don't matter.
func (r *Repo) UpsertJobAccess(ctx context.Context, a JobAccess) error {
	q := `
		INSERT INTO tracking_job_access (job_id, customer_id, driver_id, updated_at)
		VALUES ($1, $2, $3, now())
		ON CONFLICT (job_id) DO UPDATE SET
			customer_id = COALESCE(EXCLUDED.customer_id, tracking_job_access.customer_id),
			driver_id   = COALESCE(EXCLUDED.driver_id, tracking_job_access.driver_id),
			updated_at  = now()
	`
	if _, err := r.pool.Exec(ctx, q, a.JobID, a.CustomerID, a.DriverID); err != nil {
		return fmt.Errorf("upsert job access: %w", err)
	}
	return nil
}

func (r *Repo) GetJobAccess(ctx context.Context, jobID uuid.UUID) (JobAccess, error) {
	var a JobAccess
	err := r.pool.QueryRow(ctx,
		`SELECT job_id, customer_id, driver_id FROM tracking_job_access WHERE job_id = $1`, jobID,
	).Scan(&a.JobID, &a.CustomerID, &a.DriverID)
	if errors.Is(err, pgx.ErrNoRows) {
		return a, ErrJobAccessNotFound
	}
	if err != nil {
		return a, fmt.Errorf("get job access: %w", err)
	}
	return a, nil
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
