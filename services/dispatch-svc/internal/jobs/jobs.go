package jobs

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/tobiasworkstech/truck_work/pkg/audit"
	"github.com/tobiasworkstech/truck_work/pkg/cursor"
	"github.com/tobiasworkstech/truck_work/pkg/events"
)

type Status string

const (
	StatusPending        Status = "pending"
	StatusAssigned       Status = "assigned"
	StatusOffered        Status = "offered"
	StatusAccepted       Status = "accepted"
	StatusRejected       Status = "rejected"
	StatusEnRoute        Status = "en_route"         // leg 1: driving to pickup
	StatusOnSite         Status = "on_site"          // arrived at pickup
	StatusEnRouteDropoff Status = "en_route_dropoff" // leg 2: driving to dropoff
	StatusCompleted      Status = "completed"
	StatusCancelled      Status = "cancelled"
)

func (s Status) Valid() bool {
	switch s {
	case StatusPending, StatusAssigned, StatusOffered, StatusAccepted, StatusRejected,
		StatusEnRoute, StatusOnSite, StatusEnRouteDropoff, StatusCompleted, StatusCancelled:
		return true
	}
	return false
}

var (
	ErrNotFound          = errors.New("job not found")
	ErrInvalidTransition = errors.New("invalid job status transition")
	ErrDriverMismatch    = errors.New("job is not assigned to this driver")
)

type Job struct {
	ID         uuid.UUID  `json:"id"`
	CustomerID uuid.UUID  `json:"customer_id"`
	DriverID   *uuid.UUID `json:"driver_id,omitempty"`
	// CustomerName and DriverName are filled by Get and List only, so a
	// caller who may read a job can show who is on it without access to
	// the directories. Responses to writes and events leave them out.
	CustomerName *string   `json:"customer_name,omitempty"`
	DriverName   *string   `json:"driver_name,omitempty"`
	Status       Status    `json:"status"`
	Pickup       string    `json:"pickup"`
	PickupLat    *float64  `json:"pickup_lat,omitempty"`
	PickupLng    *float64  `json:"pickup_lng,omitempty"`
	Dropoff      string    `json:"dropoff"`
	DropoffLat   *float64  `json:"dropoff_lat,omitempty"`
	DropoffLng   *float64  `json:"dropoff_lng,omitempty"`
	ScheduledAt  time.Time `json:"scheduled_at"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

type CreateInput struct {
	CustomerID  uuid.UUID `json:"customer_id"`
	Pickup      string    `json:"pickup"`
	PickupLat   *float64  `json:"pickup_lat,omitempty"`
	PickupLng   *float64  `json:"pickup_lng,omitempty"`
	Dropoff     string    `json:"dropoff"`
	DropoffLat  *float64  `json:"dropoff_lat,omitempty"`
	DropoffLng  *float64  `json:"dropoff_lng,omitempty"`
	ScheduledAt time.Time `json:"scheduled_at"`
}

type ListFilter struct {
	Status     Status
	DriverID   *uuid.UUID
	CustomerID *uuid.UUID
	Limit      int
	Cursor     cursor.Cursor
}

// Page is the paginated list response: a slice + the cursor a client
// should pass back to fetch the next page (Empty() when the stream
// has been fully read).
type Page struct {
	Jobs []Job
	Next cursor.Cursor
}

type Repo struct {
	pool *pgxpool.Pool
}

func NewRepo(pool *pgxpool.Pool) *Repo {
	return &Repo{pool: pool}
}

const jobColumns = `id, customer_id, driver_id, status,
	pickup, pickup_lat, pickup_lng,
	dropoff, dropoff_lat, dropoff_lng,
	scheduled_at, created_at, updated_at`

func scanJob(s interface{ Scan(...any) error }, j *Job) error {
	return s.Scan(
		&j.ID, &j.CustomerID, &j.DriverID, &j.Status,
		&j.Pickup, &j.PickupLat, &j.PickupLng,
		&j.Dropoff, &j.DropoffLat, &j.DropoffLng,
		&j.ScheduledAt, &j.CreatedAt, &j.UpdatedAt,
	)
}

// CreateTx inserts a job within the caller's transaction. Callers that
// also enqueue an outbox event (Service.Create) reuse the same tx so
// the data row and the event commit atomically.
func (r *Repo) CreateTx(ctx context.Context, tx pgx.Tx, in CreateInput) (Job, error) {
	j := Job{
		ID:          uuid.New(),
		CustomerID:  in.CustomerID,
		Status:      StatusPending,
		Pickup:      in.Pickup,
		PickupLat:   in.PickupLat,
		PickupLng:   in.PickupLng,
		Dropoff:     in.Dropoff,
		DropoffLat:  in.DropoffLat,
		DropoffLng:  in.DropoffLng,
		ScheduledAt: in.ScheduledAt,
	}
	err := tx.QueryRow(ctx, `
		INSERT INTO jobs (id, customer_id, status, pickup, pickup_lat, pickup_lng, dropoff, dropoff_lat, dropoff_lng, scheduled_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
		RETURNING created_at, updated_at
	`, j.ID, j.CustomerID, j.Status,
		j.Pickup, j.PickupLat, j.PickupLng,
		j.Dropoff, j.DropoffLat, j.DropoffLng,
		j.ScheduledAt).Scan(&j.CreatedAt, &j.UpdatedAt)
	if err != nil {
		return Job{}, fmt.Errorf("insert job: %w", err)
	}
	return j, nil
}

// jobView is the read model: a job with the names of its customer and
// driver. Names only, never contact details.
const jobView = `SELECT j.id, j.customer_id, j.driver_id, j.status,
	j.pickup, j.pickup_lat, j.pickup_lng,
	j.dropoff, j.dropoff_lat, j.dropoff_lng,
	j.scheduled_at, j.created_at, j.updated_at,
	c.name, d.name
	FROM jobs j
	LEFT JOIN customers c ON c.id = j.customer_id
	LEFT JOIN drivers d ON d.id = j.driver_id`

func scanJobView(s interface{ Scan(...any) error }, j *Job) error {
	return s.Scan(
		&j.ID, &j.CustomerID, &j.DriverID, &j.Status,
		&j.Pickup, &j.PickupLat, &j.PickupLng,
		&j.Dropoff, &j.DropoffLat, &j.DropoffLng,
		&j.ScheduledAt, &j.CreatedAt, &j.UpdatedAt,
		&j.CustomerName, &j.DriverName,
	)
}

func (r *Repo) Get(ctx context.Context, id uuid.UUID) (Job, error) {
	var j Job
	err := scanJobView(r.pool.QueryRow(ctx, jobView+` WHERE j.id = $1`, id), &j)
	if errors.Is(err, pgx.ErrNoRows) {
		return Job{}, ErrNotFound
	}
	if err != nil {
		return Job{}, fmt.Errorf("select job: %w", err)
	}
	return j, nil
}

func (r *Repo) List(ctx context.Context, f ListFilter) (Page, error) {
	limit := f.Limit
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	// Sort by (scheduled_at, id) DESC so the timestamp tiebreaker
	// matches what the cursor encodes; without the id column the
	// keyset would skip rows that share a scheduled_at value.
	// Fetch limit+1 so we know whether there's a next page without
	// a second COUNT query.
	rows, err := r.pool.Query(ctx, jobView+`
		WHERE ($1 = '' OR j.status = $1)
		  AND ($2::uuid IS NULL OR j.driver_id = $2)
		  AND ($3::uuid IS NULL OR j.customer_id = $3)
		  AND ($4::timestamptz IS NULL
		       OR j.scheduled_at < $4::timestamptz
		       OR (j.scheduled_at = $4::timestamptz AND j.id < $5::uuid))
		ORDER BY j.scheduled_at DESC, j.id DESC
		LIMIT $6
	`,
		string(f.Status), f.DriverID, f.CustomerID,
		nullableTime(f.Cursor), nullableID(f.Cursor),
		limit+1,
	)
	if err != nil {
		return Page{}, fmt.Errorf("list jobs: %w", err)
	}
	defer rows.Close()
	out := []Job{}
	for rows.Next() {
		var j Job
		if err := scanJobView(rows, &j); err != nil {
			return Page{}, fmt.Errorf("scan job: %w", err)
		}
		out = append(out, j)
	}
	if err := rows.Err(); err != nil {
		return Page{}, err
	}
	var next cursor.Cursor
	if len(out) > limit {
		// limit+1 came back — drop the overshoot row and stamp the
		// next cursor on what was the last "real" row.
		last := out[limit-1]
		out = out[:limit]
		next = cursor.FromRow(last.ScheduledAt, last.ID)
	}
	return Page{Jobs: out, Next: next}, nil
}

// nullableTime / nullableID let the pgx driver pass SQL NULL when the
// caller supplied no cursor; the IS NULL branch in the WHERE clause
// then short-circuits and the query returns the first page.
func nullableTime(c cursor.Cursor) any {
	if c.Empty() {
		return nil
	}
	return c.Time
}

func nullableID(c cursor.Cursor) any {
	if c.Empty() {
		return nil
	}
	return c.ID
}

// AssignTx locks the job FOR UPDATE then transitions it to "offered"
// for the supplied driver. Caller owns the tx.
func (r *Repo) AssignTx(ctx context.Context, tx pgx.Tx, id, driverID uuid.UUID) (Job, error) {
	var from Status
	if err := tx.QueryRow(ctx, `SELECT status FROM jobs WHERE id = $1 FOR UPDATE`, id).Scan(&from); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Job{}, ErrNotFound
		}
		return Job{}, fmt.Errorf("lock job: %w", err)
	}
	switch from {
	case StatusPending, StatusAssigned, StatusOffered, StatusRejected:
	default:
		return Job{}, ErrInvalidTransition
	}

	var j Job
	err := scanJob(tx.QueryRow(ctx, `
		UPDATE jobs
		SET driver_id = $2,
		    status = 'offered',
		    updated_at = now()
		WHERE id = $1
		RETURNING `+jobColumns+`
	`, id, driverID), &j)
	if err != nil {
		return Job{}, fmt.Errorf("assign job: %w", err)
	}
	return j, nil
}

// UpdateStatusTx applies a job-FSM transition with row-level locking.
// Caller owns the tx so the resulting `jobs.status_changed` outbox row
// commits atomically with the data update. When driverID is non-nil
// (the caller is a driver, not staff) the job must be assigned to that
// driver — checked under the same lock, and before the FSM so a
// non-owner learns nothing about the job's current status.
func (r *Repo) UpdateStatusTx(ctx context.Context, tx pgx.Tx, id uuid.UUID, to Status, driverID *uuid.UUID) (from Status, j Job, err error) {
	if err = scanJob(tx.QueryRow(ctx, `SELECT `+jobColumns+` FROM jobs WHERE id = $1 FOR UPDATE`, id), &j); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", Job{}, ErrNotFound
		}
		return "", Job{}, fmt.Errorf("lock job: %w", err)
	}
	from = j.Status
	if driverID != nil && (j.DriverID == nil || *j.DriverID != *driverID) {
		return "", Job{}, ErrDriverMismatch
	}
	if !validTransition(from, to) {
		return "", Job{}, ErrInvalidTransition
	}

	err = scanJob(tx.QueryRow(ctx, `
		UPDATE jobs SET status = $2, updated_at = now() WHERE id = $1
		RETURNING `+jobColumns+`
	`, id, to), &j)
	if err != nil {
		return "", Job{}, fmt.Errorf("update status: %w", err)
	}
	return from, j, nil
}

// UpdateDriverOfferStatusTx accepts/rejects an offered job for the
// driver who actually owns the offer. Caller owns the tx.
func (r *Repo) UpdateDriverOfferStatusTx(ctx context.Context, tx pgx.Tx, id uuid.UUID, driverID *uuid.UUID, to Status) (from Status, j Job, err error) {
	if err = scanJob(tx.QueryRow(ctx, `SELECT `+jobColumns+` FROM jobs WHERE id = $1 FOR UPDATE`, id), &j); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", Job{}, ErrNotFound
		}
		return "", Job{}, fmt.Errorf("lock job: %w", err)
	}
	from = j.Status
	if j.DriverID == nil || (driverID != nil && *j.DriverID != *driverID) {
		return "", Job{}, ErrDriverMismatch
	}
	if from != StatusOffered && from != StatusAssigned {
		return "", Job{}, ErrInvalidTransition
	}

	err = scanJob(tx.QueryRow(ctx, `
		UPDATE jobs SET status = $2, updated_at = now() WHERE id = $1
		RETURNING `+jobColumns+`
	`, id, to), &j)
	if err != nil {
		return "", Job{}, fmt.Errorf("update offer status: %w", err)
	}
	return from, j, nil
}

type Service struct {
	repo  *Repo
	pool  *pgxpool.Pool
	pub   *events.Publisher
	audit *audit.Recorder
}

func NewService(repo *Repo, pool *pgxpool.Pool, pub *events.Publisher, rec *audit.Recorder) *Service {
	return &Service{repo: repo, pool: pool, pub: pub, audit: rec}
}

// withTx is the common wrapper that opens a transaction, runs the
// supplied closure (which writes the data row AND enqueues any outbox
// events via pub.PublishWithTx), commits, and returns. Rolling back on
// any error gives every job-state mutation a single atomic boundary
// with the resulting NATS event.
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

func (s *Service) Create(ctx context.Context, in CreateInput) (Job, error) {
	var j Job
	err := s.withTx(ctx, func(tx pgx.Tx) error {
		var err error
		j, err = s.repo.CreateTx(ctx, tx, in)
		if err != nil {
			return err
		}
		if err := s.audit.WriteTx(ctx, tx, audit.Entry{
			Action: "job.create", Resource: "job",
			ResourceID: j.ID, After: j,
		}); err != nil {
			return err
		}
		return s.pub.PublishWithTx(ctx, tx, events.SubjectJobCreated, events.JobCreated{
			JobID:      j.ID.String(),
			CustomerID: j.CustomerID.String(),
			Pickup:     j.Pickup,
			Dropoff:    j.Dropoff,
			Scheduled:  j.ScheduledAt,
		})
	})
	if err != nil {
		return Job{}, err
	}
	return j, nil
}

func (s *Service) Get(ctx context.Context, id uuid.UUID) (Job, error) {
	return s.repo.Get(ctx, id)
}

func (s *Service) List(ctx context.Context, f ListFilter) (Page, error) {
	return s.repo.List(ctx, f)
}

func (s *Service) Assign(ctx context.Context, id, driverID uuid.UUID) (Job, error) {
	var j Job
	err := s.withTx(ctx, func(tx pgx.Tx) error {
		var err error
		j, err = s.repo.AssignTx(ctx, tx, id, driverID)
		if err != nil {
			return err
		}
		return s.audit.WriteTx(ctx, tx, audit.Entry{
			Action: "job.assign", Resource: "job",
			ResourceID: j.ID, After: j,
			Metadata: map[string]any{"driver_id": driverID.String()},
		})
	})
	if err != nil {
		return Job{}, err
	}
	return j, nil
}

func (s *Service) Accept(ctx context.Context, id uuid.UUID, driverID *uuid.UUID) (Job, error) {
	var j Job
	err := s.withTx(ctx, func(tx pgx.Tx) error {
		var from Status
		var err error
		from, j, err = s.repo.UpdateDriverOfferStatusTx(ctx, tx, id, driverID, StatusAccepted)
		if err != nil {
			return err
		}
		if err := s.publishStatusChangedTx(ctx, tx, j, from, StatusAccepted); err != nil {
			return err
		}
		if j.DriverID != nil {
			return s.pub.PublishWithTx(ctx, tx, events.SubjectJobAssigned, events.JobAssigned{
				JobID:      j.ID.String(),
				CustomerID: j.CustomerID.String(),
				DriverID:   j.DriverID.String(),
				PickupLat:  j.PickupLat,
				PickupLng:  j.PickupLng,
				DropoffLat: j.DropoffLat,
				DropoffLng: j.DropoffLng,
			})
		}
		return nil
	})
	if err != nil {
		return Job{}, err
	}
	return j, nil
}

func (s *Service) Reject(ctx context.Context, id uuid.UUID, driverID *uuid.UUID) (Job, error) {
	var j Job
	err := s.withTx(ctx, func(tx pgx.Tx) error {
		var from Status
		var err error
		from, j, err = s.repo.UpdateDriverOfferStatusTx(ctx, tx, id, driverID, StatusRejected)
		if err != nil {
			return err
		}
		return s.publishStatusChangedTx(ctx, tx, j, from, StatusRejected)
	})
	if err != nil {
		return Job{}, err
	}
	return j, nil
}

// UpdateStatus applies a status transition. driverID carries the
// caller's identity when the caller is a driver (nil for staff): the
// repo refuses the transition unless the job is assigned to exactly
// that driver, so a driver can never complete — and thereby trigger
// the invoice/payout fan-out for — someone else's job.
func (s *Service) UpdateStatus(ctx context.Context, id uuid.UUID, to Status, driverID *uuid.UUID) (Job, error) {
	var j Job
	err := s.withTx(ctx, func(tx pgx.Tx) error {
		var from Status
		var err error
		from, j, err = s.repo.UpdateStatusTx(ctx, tx, id, to, driverID)
		if err != nil {
			return err
		}
		if err := s.publishStatusChangedTx(ctx, tx, j, from, to); err != nil {
			return err
		}
		if to == StatusCompleted {
			if err := s.audit.WriteTx(ctx, tx, audit.Entry{
				Action: "job.complete", Resource: "job",
				ResourceID: j.ID, After: j,
				Metadata: map[string]any{"from": string(from)},
			}); err != nil {
				return err
			}
			driverID := ""
			if j.DriverID != nil {
				driverID = j.DriverID.String()
			}
			return s.pub.PublishWithTx(ctx, tx, events.SubjectJobCompleted, events.JobCompleted{
				JobID:      j.ID.String(),
				CustomerID: j.CustomerID.String(),
				DriverID:   driverID,
				Pickup:     j.Pickup,
				Dropoff:    j.Dropoff,
			})
		}
		return nil
	})
	if err != nil {
		return Job{}, err
	}
	return j, nil
}

func (s *Service) publishStatusChangedTx(ctx context.Context, tx pgx.Tx, j Job, from, to Status) error {
	if from == to {
		return nil
	}
	return s.pub.PublishWithTx(ctx, tx, events.SubjectJobStatusChanged, events.JobStatusChanged{
		JobID: j.ID.String(),
		From:  string(from),
		To:    string(to),
	})
}

func validTransition(from, to Status) bool {
	if from == to {
		return true
	}
	switch from {
	case StatusPending:
		return to == StatusOffered || to == StatusCancelled
	case StatusAssigned:
		return to == StatusAccepted || to == StatusRejected || to == StatusCancelled || to == StatusEnRoute
	case StatusOffered:
		return to == StatusAccepted || to == StatusRejected || to == StatusCancelled
	case StatusAccepted:
		return to == StatusEnRoute || to == StatusCancelled
	case StatusEnRoute:
		return to == StatusOnSite || to == StatusCancelled
	case StatusOnSite:
		// on_site → en_route_dropoff is the new explicit "start driving
		// back" transition. on_site → completed stays valid so a simple
		// flow that skips the second leg (driver closes the ticket at
		// pickup) still works.
		return to == StatusEnRouteDropoff || to == StatusCompleted || to == StatusCancelled
	case StatusEnRouteDropoff:
		return to == StatusCompleted || to == StatusCancelled
	default:
		return false
	}
}
