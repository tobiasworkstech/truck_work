package jobs

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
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
	ErrOfferExpired      = errors.New("job offer has expired")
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
	// Set only while the job is offered. OfferExpiresAt is also nil when
	// offers do not expire. Customers never see either.
	OfferedAt      *time.Time `json:"offered_at,omitempty"`
	OfferExpiresAt *time.Time `json:"offer_expires_at,omitempty"`
	// Set on the loads of an order.
	OrderID    *uuid.UUID `json:"order_id,omitempty"`
	LoadNumber *int       `json:"load_number,omitempty"`
	Material   *string    `json:"material,omitempty"`
	// OpenIncidents is filled by Get and List only; customers never see it.
	OpenIncidents *int `json:"open_incidents,omitempty"`
	// UnreadMessages is filled on reads for staff and the job's driver.
	UnreadMessages *int `json:"unread_messages,omitempty"`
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
	// Set by orders, never from a request body.
	OrderID      *uuid.UUID `json:"-"`
	LoadNumber   *int       `json:"-"`
	Material     *string    `json:"-"`
	LoadsOrdered int        `json:"-"`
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
	scheduled_at, created_at, updated_at, offered_at, offer_expires_at,
	order_id, load_number, material`

func scanJob(s interface{ Scan(...any) error }, j *Job) error {
	return s.Scan(
		&j.ID, &j.CustomerID, &j.DriverID, &j.Status,
		&j.Pickup, &j.PickupLat, &j.PickupLng,
		&j.Dropoff, &j.DropoffLat, &j.DropoffLng,
		&j.ScheduledAt, &j.CreatedAt, &j.UpdatedAt, &j.OfferedAt, &j.OfferExpiresAt,
		&j.OrderID, &j.LoadNumber, &j.Material,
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
		OrderID:     in.OrderID,
		LoadNumber:  in.LoadNumber,
		Material:    in.Material,
	}
	err := tx.QueryRow(ctx, `
		INSERT INTO jobs (id, customer_id, status, pickup, pickup_lat, pickup_lng, dropoff, dropoff_lat, dropoff_lng, scheduled_at,
			order_id, load_number, material)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)
		RETURNING created_at, updated_at
	`, j.ID, j.CustomerID, j.Status,
		j.Pickup, j.PickupLat, j.PickupLng,
		j.Dropoff, j.DropoffLat, j.DropoffLng,
		j.ScheduledAt, j.OrderID, j.LoadNumber, j.Material).Scan(&j.CreatedAt, &j.UpdatedAt)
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
	j.scheduled_at, j.created_at, j.updated_at, j.offered_at, j.offer_expires_at,
	j.order_id, j.load_number, j.material,
	c.name, d.name,
	(SELECT count(*) FROM job_incidents i WHERE i.job_id = j.id AND i.status = 'open')
	FROM jobs j
	LEFT JOIN customers c ON c.id = j.customer_id
	LEFT JOIN drivers d ON d.id = j.driver_id`

func scanJobView(s interface{ Scan(...any) error }, j *Job) error {
	return s.Scan(
		&j.ID, &j.CustomerID, &j.DriverID, &j.Status,
		&j.Pickup, &j.PickupLat, &j.PickupLng,
		&j.Dropoff, &j.DropoffLat, &j.DropoffLng,
		&j.ScheduledAt, &j.CreatedAt, &j.UpdatedAt, &j.OfferedAt, &j.OfferExpiresAt,
		&j.OrderID, &j.LoadNumber, &j.Material,
		&j.CustomerName, &j.DriverName, &j.OpenIncidents,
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

// lockJob reads a job FOR UPDATE. expired reports, by the database clock,
// whether the offer it carries has run out.
func (r *Repo) lockJob(ctx context.Context, tx pgx.Tx, id uuid.UUID) (j Job, expired bool, err error) {
	err = tx.QueryRow(ctx, `SELECT `+jobColumns+`,
		COALESCE(offer_expires_at <= clock_timestamp(), false)
		FROM jobs WHERE id = $1 FOR UPDATE`, id).Scan(
		&j.ID, &j.CustomerID, &j.DriverID, &j.Status,
		&j.Pickup, &j.PickupLat, &j.PickupLng,
		&j.Dropoff, &j.DropoffLat, &j.DropoffLng,
		&j.ScheduledAt, &j.CreatedAt, &j.UpdatedAt, &j.OfferedAt, &j.OfferExpiresAt,
		&j.OrderID, &j.LoadNumber, &j.Material,
		&expired)
	if errors.Is(err, pgx.ErrNoRows) {
		return Job{}, false, ErrNotFound
	}
	if err != nil {
		return Job{}, false, fmt.Errorf("lock job: %w", err)
	}
	return j, expired, nil
}

// AssignTx locks the job FOR UPDATE then offers it to the driver. changed is
// false when that driver already holds the unexpired offer. from and the
// offer's expiry are recorded by the caller. ttl 0 means no expiry.
func (r *Repo) AssignTx(ctx context.Context, tx pgx.Tx, id, driverID uuid.UUID, ttl time.Duration) (from Status, j Job, changed bool, err error) {
	j, expired, err := r.lockJob(ctx, tx, id)
	if err != nil {
		return "", Job{}, false, err
	}
	from = j.Status
	switch from {
	case StatusPending, StatusAssigned, StatusOffered, StatusRejected:
	default:
		return "", Job{}, false, ErrInvalidTransition
	}
	if from == StatusOffered && j.DriverID != nil && *j.DriverID == driverID && (ttl <= 0 || !expired) {
		return from, j, false, nil
	}

	j, err = r.offerTx(ctx, tx, id, driverID, ttl)
	if err != nil {
		return "", Job{}, false, err
	}
	return from, j, true, nil
}

// offerTx puts an offer of the job to the driver on a row the caller has locked.
func (r *Repo) offerTx(ctx context.Context, tx pgx.Tx, id, driverID uuid.UUID, ttl time.Duration) (Job, error) {
	var j Job
	err := scanJob(tx.QueryRow(ctx, `
		UPDATE jobs
		SET driver_id = $2,
		    driver_since = CASE WHEN driver_id IS DISTINCT FROM $2 THEN clock_timestamp() ELSE driver_since END,
		    status = 'offered',
		    offered_at = clock_timestamp(),
		    offer_expires_at = CASE WHEN $3::float8 > 0
		        THEN clock_timestamp() + $3::float8 * interval '1 second' END,
		    updated_at = now()
		WHERE id = $1
		RETURNING `+jobColumns+`
	`, id, driverID, ttl.Seconds()), &j)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23503" {
		return Job{}, ErrUnknownDriver
	}
	if err != nil {
		return Job{}, fmt.Errorf("assign job: %w", err)
	}
	return j, nil
}

// driverWarnings lists why offering jobID to the driver is questionable.
func (r *Repo) driverWarnings(ctx context.Context, tx pgx.Tx, driverID, jobID uuid.UUID) ([]string, error) {
	var onDuty, busy bool
	err := tx.QueryRow(ctx, `
		SELECT on_duty, EXISTS (
			SELECT 1 FROM jobs WHERE driver_id = d.id AND id <> $2
			AND status IN ('accepted','en_route','on_site','en_route_dropoff'))
		FROM drivers d WHERE d.id = $1
	`, driverID, jobID).Scan(&onDuty, &busy)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("driver warnings: %w", err)
	}
	var out []string
	if !onDuty {
		out = append(out, "off_duty")
	}
	if busy {
		out = append(out, "busy")
	}
	return out, nil
}

// setStatusTx writes a new status. Any change of status ends the offer.
func (r *Repo) setStatusTx(ctx context.Context, tx pgx.Tx, id uuid.UUID, to Status) (Job, error) {
	var j Job
	err := scanJob(tx.QueryRow(ctx, `
		UPDATE jobs SET status = $2, offered_at = NULL, offer_expires_at = NULL, updated_at = now()
		WHERE id = $1
		RETURNING `+jobColumns+`
	`, id, to), &j)
	if err != nil {
		return Job{}, fmt.Errorf("update status: %w", err)
	}
	return j, nil
}

// UpdateStatusTx applies a job-FSM transition with row-level locking.
// Caller owns the tx so the resulting `jobs.status_changed` outbox row
// commits atomically with the data update. When driverID is non-nil
// (the caller is a driver, not staff) the job must be assigned to that
// driver — checked under the same lock, and before the FSM so a
// non-owner learns nothing about the job's current status. A request for
// the current status changes nothing and returns from == to.
func (r *Repo) UpdateStatusTx(ctx context.Context, tx pgx.Tx, id uuid.UUID, to Status, driverID *uuid.UUID) (from Status, j Job, err error) {
	j, _, err = r.lockJob(ctx, tx, id)
	if err != nil {
		return "", Job{}, err
	}
	from = j.Status
	if driverID != nil && (j.DriverID == nil || *j.DriverID != *driverID) {
		return "", Job{}, ErrDriverMismatch
	}
	if !validTransition(from, to) {
		return "", Job{}, ErrInvalidTransition
	}
	if from == to {
		return from, j, nil
	}
	j, err = r.setStatusTx(ctx, tx, id, to)
	if err != nil {
		return "", Job{}, err
	}
	return from, j, nil
}

// UpdateDriverOfferStatusTx accepts/rejects an offered job for the
// driver who actually owns the offer. Caller owns the tx. With
// enforceExpiry an offer past its expiry cannot be accepted.
func (r *Repo) UpdateDriverOfferStatusTx(ctx context.Context, tx pgx.Tx, id uuid.UUID, driverID *uuid.UUID, to Status, enforceExpiry bool) (from Status, j Job, err error) {
	j, expired, err := r.lockJob(ctx, tx, id)
	if err != nil {
		return "", Job{}, err
	}
	from = j.Status
	if j.DriverID == nil || (driverID != nil && *j.DriverID != *driverID) {
		// The sweeper may already have taken an expired offer back.
		if to == StatusAccepted && driverID != nil {
			lapsed, err := r.offerLapsed(ctx, tx, id, *driverID)
			if err != nil {
				return "", Job{}, err
			}
			if lapsed {
				return "", Job{}, ErrOfferExpired
			}
		}
		return "", Job{}, ErrDriverMismatch
	}
	if from != StatusOffered && from != StatusAssigned {
		return "", Job{}, ErrInvalidTransition
	}
	if to == StatusAccepted && from == StatusOffered && enforceExpiry && expired {
		return "", Job{}, ErrOfferExpired
	}
	j, err = r.setStatusTx(ctx, tx, id, to)
	if err != nil {
		return "", Job{}, err
	}
	return from, j, nil
}

type expiredOffer struct {
	jobID, customerID, driverID uuid.UUID
}

const expireBatch = 100

// expireOffersTx returns up to expireBatch lapsed offers to pending. Locked
// rows are skipped, so an accept in progress and other replicas are left alone.
func (r *Repo) expireOffersTx(ctx context.Context, tx pgx.Tx) ([]expiredOffer, error) {
	rows, err := tx.Query(ctx, `
		WITH due AS (
			SELECT id, driver_id FROM jobs
			WHERE status = 'offered' AND offer_expires_at <= clock_timestamp()
			ORDER BY offer_expires_at
			LIMIT $1
			FOR UPDATE SKIP LOCKED
		)
		UPDATE jobs j
		SET status = 'pending', driver_id = NULL, offered_at = NULL,
		    offer_expires_at = NULL, updated_at = now()
		FROM due WHERE j.id = due.id
		RETURNING j.id, j.customer_id, COALESCE(due.driver_id, '00000000-0000-0000-0000-000000000000')
	`, expireBatch)
	if err != nil {
		return nil, fmt.Errorf("expire offers: %w", err)
	}
	defer rows.Close()
	var out []expiredOffer
	for rows.Next() {
		var e expiredOffer
		if err := rows.Scan(&e.jobID, &e.customerID, &e.driverID); err != nil {
			return nil, fmt.Errorf("scan expired offer: %w", err)
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

type Service struct {
	repo  *Repo
	pool  *pgxpool.Pool
	pub   *events.Publisher
	audit *audit.Recorder
	// offerTTL is how long an offer stands. 0 = until someone acts.
	offerTTL  time.Duration
	detention DetentionRates
	metrics   *Metrics
}

// WithOfferTTL sets how long an offer stands before it expires.
func (s *Service) WithOfferTTL(ttl time.Duration) *Service {
	s.offerTTL = ttl
	return s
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
		j, err = s.CreateInTx(ctx, tx, in)
		return err
	})
	if err != nil {
		return Job{}, err
	}
	return j, nil
}

// CreateInTx creates a job, with its audit entry, timeline row and event, in
// the caller's transaction.
func (s *Service) CreateInTx(ctx context.Context, tx pgx.Tx, in CreateInput) (Job, error) {
	j, err := s.repo.CreateTx(ctx, tx, in)
	if err != nil {
		return Job{}, err
	}
	if err := s.audit.WriteTx(ctx, tx, audit.Entry{
		Action: "job.create", Resource: "job",
		ResourceID: j.ID, After: j,
	}); err != nil {
		return Job{}, err
	}
	if _, err := s.record(ctx, tx, j.ID, "", StatusPending, nil, Why{}); err != nil {
		return Job{}, err
	}
	ev := events.JobCreated{
		JobID:        j.ID.String(),
		CustomerID:   j.CustomerID.String(),
		Pickup:       j.Pickup,
		Dropoff:      j.Dropoff,
		Scheduled:    j.ScheduledAt,
		LoadsOrdered: in.LoadsOrdered,
	}
	if j.OrderID != nil {
		ev.OrderID = j.OrderID.String()
	}
	if j.LoadNumber != nil {
		ev.LoadNumber = *j.LoadNumber
	}
	if err := s.pub.PublishWithTx(ctx, tx, events.SubjectJobCreated, ev); err != nil {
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

// Assignment is the result of an offer: the job and why it was questionable.
type Assignment struct {
	Job
	Warnings []string `json:"warnings,omitempty"`
}

func (s *Service) Assign(ctx context.Context, id, driverID uuid.UUID) (Assignment, error) {
	var out Assignment
	err := s.withTx(ctx, func(tx pgx.Tx) error {
		from, j, changed, err := s.repo.AssignTx(ctx, tx, id, driverID, s.offerTTL)
		if err != nil {
			return err
		}
		out.Job = j
		if out.Warnings, err = s.repo.driverWarnings(ctx, tx, driverID, id); err != nil {
			return err
		}
		if !changed {
			return nil
		}
		if err := s.audit.WriteTx(ctx, tx, audit.Entry{
			Action: "job.assign", Resource: "job",
			ResourceID: j.ID, After: j,
			Metadata: map[string]any{"driver_id": driverID.String()},
		}); err != nil {
			return err
		}
		if _, err := s.record(ctx, tx, j.ID, from, StatusOffered, &driverID, Why{}); err != nil {
			return err
		}
		return s.publishOfferTx(ctx, tx, j, driverID)
	})
	if err != nil {
		return Assignment{}, err
	}
	return out, nil
}

func (s *Service) publishOfferTx(ctx context.Context, tx pgx.Tx, j Job, driverID uuid.UUID) error {
	return s.pub.PublishWithTx(ctx, tx, events.SubjectJobOffered, events.JobOffered{
		JobID:      j.ID.String(),
		DriverID:   driverID.String(),
		CustomerID: j.CustomerID.String(),
		Pickup:     j.Pickup,
		Dropoff:    j.Dropoff,
		Scheduled:  j.ScheduledAt,
		ExpiresAt:  j.OfferExpiresAt,
	})
}

func (s *Service) Accept(ctx context.Context, id uuid.UUID, driverID *uuid.UUID) (Job, error) {
	var j Job
	var offeredAt *time.Time
	err := s.withTx(ctx, func(tx pgx.Tx) error {
		var err error
		j, offeredAt, err = s.acceptTx(ctx, tx, id, driverID)
		return err
	})
	if err != nil {
		return Job{}, err
	}
	s.observeAccept(offeredAt)
	return j, nil
}

// acceptTx also returns when the accepted offer was made.
func (s *Service) acceptTx(ctx context.Context, tx pgx.Tx, id uuid.UUID, driverID *uuid.UUID) (Job, *time.Time, error) {
	cur, _, err := s.repo.lockJob(ctx, tx, id)
	if err != nil {
		return Job{}, nil, err
	}
	from, j, err := s.repo.UpdateDriverOfferStatusTx(ctx, tx, id, driverID, StatusAccepted, s.offerTTL > 0)
	if err != nil {
		return Job{}, nil, err
	}
	seq, err := s.statusChangedTx(ctx, tx, j, from, StatusAccepted, Why{})
	if err != nil {
		return Job{}, nil, err
	}
	err = s.pub.PublishWithTx(ctx, tx, events.SubjectJobAssigned, events.JobAssigned{
		JobID:      j.ID.String(),
		CustomerID: j.CustomerID.String(),
		DriverID:   j.DriverID.String(),
		PickupLat:  j.PickupLat,
		PickupLng:  j.PickupLng,
		DropoffLat: j.DropoffLat,
		DropoffLng: j.DropoffLng,
		Seq:        seq,
	})
	if err != nil {
		return Job{}, nil, err
	}
	return j, cur.OfferedAt, nil
}

func (s *Service) Reject(ctx context.Context, id uuid.UUID, driverID *uuid.UUID, why Why) (Job, error) {
	var j Job
	err := s.withTx(ctx, func(tx pgx.Tx) error {
		var from Status
		var err error
		from, j, err = s.repo.UpdateDriverOfferStatusTx(ctx, tx, id, driverID, StatusRejected, false)
		if err != nil {
			return err
		}
		_, err = s.statusChangedTx(ctx, tx, j, from, StatusRejected, why)
		return err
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
// the invoice/payout fan-out for — someone else's job. why is kept only
// for a cancellation. A request for the current status changes nothing.
func (s *Service) UpdateStatus(ctx context.Context, id uuid.UUID, to Status, driverID *uuid.UUID, why Why) (Job, error) {
	if to != StatusCancelled {
		why = Why{}
	}
	var j Job
	var offeredAt *time.Time
	err := s.withTx(ctx, func(tx pgx.Tx) error {
		// Accepting goes through Accept, which also announces the
		// assignment that creates the ticket.
		if to == StatusAccepted {
			cur, _, err := s.repo.lockJob(ctx, tx, id)
			if err != nil {
				return err
			}
			if driverID != nil && (cur.DriverID == nil || *cur.DriverID != *driverID) {
				return ErrDriverMismatch
			}
			if cur.Status == StatusAccepted {
				j = cur
				return nil
			}
			if cur.DriverID == nil {
				return ErrInvalidTransition
			}
			j, offeredAt, err = s.acceptTx(ctx, tx, id, driverID)
			return err
		}
		var from Status
		var err error
		from, j, err = s.repo.UpdateStatusTx(ctx, tx, id, to, driverID)
		if err != nil || from == to {
			return err
		}
		seq, err := s.statusChangedTx(ctx, tx, j, from, to, why)
		if err != nil {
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
			d, err := s.detentionTx(ctx, tx, j.ID)
			if err != nil {
				return err
			}
			return s.pub.PublishWithTx(ctx, tx, events.SubjectJobCompleted, events.JobCompleted{
				JobID:                  j.ID.String(),
				CustomerID:             j.CustomerID.String(),
				DriverID:               driverID,
				Pickup:                 j.Pickup,
				Dropoff:                j.Dropoff,
				Seq:                    seq,
				DetentionMinutes:       d.BillableMinutes,
				DetentionCustomerCents: d.CustomerCents,
				DetentionDriverMinutes: d.DriverBillableMinutes,
				DetentionDriverCents:   d.DriverCents,
			})
		}
		return nil
	})
	if err != nil {
		return Job{}, err
	}
	s.observeAccept(offeredAt)
	return j, nil
}

// statusChangedTx records a transition on the timeline and announces it, and
// closes the job's order when this was its last open load. It returns the
// transition's sequence number.
func (s *Service) statusChangedTx(ctx context.Context, tx pgx.Tx, j Job, from, to Status, why Why) (int64, error) {
	seq, err := s.record(ctx, tx, j.ID, from, to, j.DriverID, why)
	if err != nil {
		return 0, err
	}
	if j.OrderID != nil && (to == StatusCompleted || to == StatusCancelled) {
		if err := s.repo.refreshOrderTx(ctx, tx, *j.OrderID); err != nil {
			return 0, err
		}
	}
	ev := events.JobStatusChanged{
		JobID:      j.ID.String(),
		From:       string(from),
		To:         string(to),
		Reason:     why.Reason,
		CustomerID: j.CustomerID.String(),
		Seq:        seq,
	}
	if j.DriverID != nil {
		ev.DriverID = j.DriverID.String()
	}
	return seq, s.pub.PublishWithTx(ctx, tx, events.SubjectJobStatusChanged, ev)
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
	case StatusRejected:
		return to == StatusCancelled
	default:
		return false
	}
}
