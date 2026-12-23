// Package bookings owns booking requests: a customer asks for a haul and staff
// approve it into a job or decline it.
package bookings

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
	"github.com/tobiasworkstech/truck_work/services/dispatch-svc/internal/jobs"
)

type Status string

const (
	StatusPending   Status = "pending"
	StatusApproved  Status = "approved"
	StatusDeclined  Status = "declined"
	StatusWithdrawn Status = "withdrawn"
)

func (s Status) Valid() bool {
	switch s {
	case StatusPending, StatusApproved, StatusDeclined, StatusWithdrawn:
		return true
	}
	return false
}

// maxPending is how many undecided requests one customer may hold.
const maxPending = 20

var (
	ErrNotFound        = errors.New("booking request not found")
	ErrDecided         = errors.New("booking request is already decided")
	ErrTooMany         = errors.New("too many pending booking requests")
	ErrUnknownCustomer = errors.New("unknown customer")
)

type Booking struct {
	ID            uuid.UUID  `json:"id"`
	CustomerID    uuid.UUID  `json:"customer_id"`
	Pickup        string     `json:"pickup"`
	PickupLat     *float64   `json:"pickup_lat,omitempty"`
	PickupLng     *float64   `json:"pickup_lng,omitempty"`
	Dropoff       string     `json:"dropoff"`
	DropoffLat    *float64   `json:"dropoff_lat,omitempty"`
	DropoffLng    *float64   `json:"dropoff_lng,omitempty"`
	Material      string     `json:"material,omitempty"`
	Notes         string     `json:"notes,omitempty"`
	RequestedFor  time.Time  `json:"requested_for"`
	Status        Status     `json:"status"`
	DeclineReason string     `json:"decline_reason,omitempty"`
	JobID         *uuid.UUID `json:"job_id,omitempty"`
	CreatedAt     time.Time  `json:"created_at"`
	UpdatedAt     time.Time  `json:"updated_at"`
	DecidedAt     *time.Time `json:"decided_at,omitempty"`
	// DecidedBy is a user's subject; only staff see it.
	DecidedBy string `json:"decided_by,omitempty"`
}

type CreateInput struct {
	CustomerID   uuid.UUID `json:"customer_id"`
	Pickup       string    `json:"pickup"`
	PickupLat    *float64  `json:"pickup_lat,omitempty"`
	PickupLng    *float64  `json:"pickup_lng,omitempty"`
	Dropoff      string    `json:"dropoff"`
	DropoffLat   *float64  `json:"dropoff_lat,omitempty"`
	DropoffLng   *float64  `json:"dropoff_lng,omitempty"`
	Material     string    `json:"material"`
	Notes        string    `json:"notes"`
	RequestedFor time.Time `json:"requested_for"`
}

type ListFilter struct {
	Status     Status
	CustomerID *uuid.UUID
	Limit      int
	Cursor     cursor.Cursor
}

type Page struct {
	Bookings []Booking
	Next     cursor.Cursor
}

type Repo struct {
	pool *pgxpool.Pool
}

func NewRepo(pool *pgxpool.Pool) *Repo {
	return &Repo{pool: pool}
}

const columns = `id, customer_id, pickup, pickup_lat, pickup_lng, dropoff, dropoff_lat, dropoff_lng,
	material, notes, requested_at_time, status, decline_reason, job_id,
	created_at, updated_at, decided_at, COALESCE(decided_by, '')`

func scan(s interface{ Scan(...any) error }, b *Booking) error {
	return s.Scan(&b.ID, &b.CustomerID, &b.Pickup, &b.PickupLat, &b.PickupLng,
		&b.Dropoff, &b.DropoffLat, &b.DropoffLng, &b.Material, &b.Notes, &b.RequestedFor,
		&b.Status, &b.DeclineReason, &b.JobID, &b.CreatedAt, &b.UpdatedAt, &b.DecidedAt, &b.DecidedBy)
}

// CreateTx inserts a pending request. The customer row is locked so that
// concurrent requests cannot pass the cap together.
func (r *Repo) CreateTx(ctx context.Context, tx pgx.Tx, in CreateInput) (Booking, error) {
	var found int
	err := tx.QueryRow(ctx, `SELECT 1 FROM customers WHERE id = $1 FOR NO KEY UPDATE`, in.CustomerID).Scan(&found)
	if errors.Is(err, pgx.ErrNoRows) {
		return Booking{}, ErrUnknownCustomer
	}
	if err != nil {
		return Booking{}, fmt.Errorf("lock customer: %w", err)
	}
	var pending int
	if err := tx.QueryRow(ctx,
		`SELECT count(*) FROM booking_requests WHERE customer_id = $1 AND status = 'pending'`,
		in.CustomerID).Scan(&pending); err != nil {
		return Booking{}, fmt.Errorf("count pending: %w", err)
	}
	if pending >= maxPending {
		return Booking{}, ErrTooMany
	}
	var b Booking
	err = scan(tx.QueryRow(ctx, `
		INSERT INTO booking_requests (id, customer_id, pickup, pickup_lat, pickup_lng,
			dropoff, dropoff_lat, dropoff_lng, material, notes, requested_at_time)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
		RETURNING `+columns,
		uuid.New(), in.CustomerID, in.Pickup, in.PickupLat, in.PickupLng,
		in.Dropoff, in.DropoffLat, in.DropoffLng, in.Material, in.Notes, in.RequestedFor), &b)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23503" {
		return Booking{}, ErrUnknownCustomer
	}
	if err != nil {
		return Booking{}, fmt.Errorf("insert booking request: %w", err)
	}
	return b, nil
}

func (r *Repo) Get(ctx context.Context, id uuid.UUID) (Booking, error) {
	var b Booking
	err := scan(r.pool.QueryRow(ctx, `SELECT `+columns+` FROM booking_requests WHERE id = $1`, id), &b)
	if errors.Is(err, pgx.ErrNoRows) {
		return Booking{}, ErrNotFound
	}
	if err != nil {
		return Booking{}, fmt.Errorf("select booking request: %w", err)
	}
	return b, nil
}

func (r *Repo) List(ctx context.Context, f ListFilter) (Page, error) {
	limit := f.Limit
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	var at, id any
	if !f.Cursor.Empty() {
		at, id = f.Cursor.Time, f.Cursor.ID
	}
	rows, err := r.pool.Query(ctx, `
		SELECT `+columns+` FROM booking_requests
		WHERE ($1 = '' OR status = $1)
		  AND ($2::uuid IS NULL OR customer_id = $2)
		  AND ($3::timestamptz IS NULL
		       OR created_at < $3::timestamptz
		       OR (created_at = $3::timestamptz AND id < $4::uuid))
		ORDER BY created_at DESC, id DESC
		LIMIT $5
	`, string(f.Status), f.CustomerID, at, id, limit+1)
	if err != nil {
		return Page{}, fmt.Errorf("list booking requests: %w", err)
	}
	defer rows.Close()
	out := []Booking{}
	for rows.Next() {
		var b Booking
		if err := scan(rows, &b); err != nil {
			return Page{}, fmt.Errorf("scan booking request: %w", err)
		}
		out = append(out, b)
	}
	if err := rows.Err(); err != nil {
		return Page{}, err
	}
	var next cursor.Cursor
	if len(out) > limit {
		last := out[limit-1]
		out = out[:limit]
		next = cursor.FromRow(last.CreatedAt, last.ID)
	}
	return Page{Bookings: out, Next: next}, nil
}

// lockPendingTx locks a request that is still to be decided.
func (r *Repo) lockPendingTx(ctx context.Context, tx pgx.Tx, id uuid.UUID) (Booking, error) {
	var b Booking
	err := scan(tx.QueryRow(ctx, `SELECT `+columns+` FROM booking_requests WHERE id = $1 FOR UPDATE`, id), &b)
	if errors.Is(err, pgx.ErrNoRows) {
		return Booking{}, ErrNotFound
	}
	if err != nil {
		return Booking{}, fmt.Errorf("lock booking request: %w", err)
	}
	if b.Status != StatusPending {
		return Booking{}, ErrDecided
	}
	return b, nil
}

func (r *Repo) decideTx(ctx context.Context, tx pgx.Tx, id uuid.UUID, to Status, reason string, jobID *uuid.UUID, by string) (Booking, error) {
	var b Booking
	err := scan(tx.QueryRow(ctx, `
		UPDATE booking_requests
		SET status = $2, decline_reason = $3, job_id = $4, decided_by = NULLIF($5, ''),
		    decided_at = now(), updated_at = now()
		WHERE id = $1
		RETURNING `+columns, id, to, reason, jobID, by), &b)
	if err != nil {
		return Booking{}, fmt.Errorf("decide booking request: %w", err)
	}
	return b, nil
}

// JobCreator creates the job of an approved request in the same transaction.
type JobCreator interface {
	CreateInTx(ctx context.Context, tx pgx.Tx, in jobs.CreateInput) (jobs.Job, error)
}

type Service struct {
	repo  *Repo
	pool  *pgxpool.Pool
	pub   *events.Publisher
	audit *audit.Recorder
	jobs  JobCreator
}

func NewService(repo *Repo, pool *pgxpool.Pool, pub *events.Publisher, rec *audit.Recorder, jc JobCreator) *Service {
	return &Service{repo: repo, pool: pool, pub: pub, audit: rec, jobs: jc}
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

func (s *Service) Create(ctx context.Context, in CreateInput) (Booking, error) {
	var b Booking
	err := s.withTx(ctx, func(tx pgx.Tx) error {
		var err error
		if b, err = s.repo.CreateTx(ctx, tx, in); err != nil {
			return err
		}
		return s.pub.PublishWithTx(ctx, tx, events.SubjectBookingRequested, events.BookingRequested{
			BookingRequestID: b.ID.String(),
			CustomerID:       b.CustomerID.String(),
			Pickup:           b.Pickup,
			Dropoff:          b.Dropoff,
			RequestedFor:     b.RequestedFor,
		})
	})
	if err != nil {
		return Booking{}, err
	}
	return b, nil
}

func (s *Service) Get(ctx context.Context, id uuid.UUID) (Booking, error) {
	return s.repo.Get(ctx, id)
}

func (s *Service) List(ctx context.Context, f ListFilter) (Page, error) {
	return s.repo.List(ctx, f)
}

// ApproveInput is what staff may change while approving. A nil time keeps the
// one the customer asked for; nil coordinates keep the customer's pins. Each
// pair is set together.
type ApproveInput struct {
	ScheduledAt *time.Time `json:"scheduled_at"`
	PickupLat   *float64   `json:"pickup_lat"`
	PickupLng   *float64   `json:"pickup_lng"`
	DropoffLat  *float64   `json:"dropoff_lat"`
	DropoffLng  *float64   `json:"dropoff_lng"`
}

// job is the job an approved request turns into.
func (in ApproveInput) job(b Booking) jobs.CreateInput {
	out := jobs.CreateInput{
		CustomerID: b.CustomerID,
		Pickup:     b.Pickup, PickupLat: b.PickupLat, PickupLng: b.PickupLng,
		Dropoff: b.Dropoff, DropoffLat: b.DropoffLat, DropoffLng: b.DropoffLng,
		ScheduledAt: b.RequestedFor,
	}
	if in.ScheduledAt != nil {
		out.ScheduledAt = *in.ScheduledAt
	}
	if in.PickupLat != nil && in.PickupLng != nil {
		out.PickupLat, out.PickupLng = in.PickupLat, in.PickupLng
	}
	if in.DropoffLat != nil && in.DropoffLng != nil {
		out.DropoffLat, out.DropoffLng = in.DropoffLat, in.DropoffLng
	}
	return out
}

// Approve turns a pending request into a job.
func (s *Service) Approve(ctx context.Context, id uuid.UUID, in ApproveInput, by string) (Booking, jobs.Job, error) {
	var b Booking
	var j jobs.Job
	err := s.withTx(ctx, func(tx pgx.Tx) error {
		cur, err := s.repo.lockPendingTx(ctx, tx, id)
		if err != nil {
			return err
		}
		j, err = s.jobs.CreateInTx(ctx, tx, in.job(cur))
		if err != nil {
			return err
		}
		if b, err = s.repo.decideTx(ctx, tx, id, StatusApproved, "", &j.ID, by); err != nil {
			return err
		}
		return s.audit.WriteTx(ctx, tx, audit.Entry{
			Action: "booking.approve", Resource: "booking_request", ResourceID: b.ID,
			Metadata: map[string]any{"job_id": j.ID.String()},
		})
	})
	if err != nil {
		return Booking{}, jobs.Job{}, err
	}
	return b, j, nil
}

func (s *Service) Decline(ctx context.Context, id uuid.UUID, reason, by string) (Booking, error) {
	var b Booking
	err := s.withTx(ctx, func(tx pgx.Tx) error {
		if _, err := s.repo.lockPendingTx(ctx, tx, id); err != nil {
			return err
		}
		var err error
		if b, err = s.repo.decideTx(ctx, tx, id, StatusDeclined, reason, nil, by); err != nil {
			return err
		}
		if err := s.audit.WriteTx(ctx, tx, audit.Entry{
			Action: "booking.decline", Resource: "booking_request", ResourceID: b.ID,
		}); err != nil {
			return err
		}
		return s.pub.PublishWithTx(ctx, tx, events.SubjectBookingDeclined, events.BookingDeclined{
			BookingRequestID: b.ID.String(),
			CustomerID:       b.CustomerID.String(),
			Reason:           reason,
		})
	})
	if err != nil {
		return Booking{}, err
	}
	return b, nil
}

// Withdraw lets the owner take back a pending request. owner nil means the
// caller is not restricted (auth off). Someone else's request reads as
// missing.
func (s *Service) Withdraw(ctx context.Context, id uuid.UUID, owner *uuid.UUID, by string) (Booking, error) {
	var b Booking
	err := s.withTx(ctx, func(tx pgx.Tx) error {
		if owner != nil {
			var customerID uuid.UUID
			err := tx.QueryRow(ctx, `SELECT customer_id FROM booking_requests WHERE id = $1`, id).Scan(&customerID)
			if errors.Is(err, pgx.ErrNoRows) || (err == nil && customerID != *owner) {
				return ErrNotFound
			}
			if err != nil {
				return fmt.Errorf("booking owner: %w", err)
			}
		}
		if _, err := s.repo.lockPendingTx(ctx, tx, id); err != nil {
			return err
		}
		var err error
		b, err = s.repo.decideTx(ctx, tx, id, StatusWithdrawn, "", nil, by)
		return err
	})
	if err != nil {
		return Booking{}, err
	}
	return b, nil
}
