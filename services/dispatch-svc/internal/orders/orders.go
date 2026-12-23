// Package orders owns orders (N loads of one haul) and the schedules that
// repeat them.
package orders

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/tobiasworkstech/truck_work/pkg/audit"
	"github.com/tobiasworkstech/truck_work/pkg/cursor"
	"github.com/tobiasworkstech/truck_work/services/dispatch-svc/internal/jobs"
)

const (
	StatusOpen      = "open"
	StatusCompleted = "completed"
	StatusCancelled = "cancelled"

	maxLoads    = 200
	maxPlace    = 500
	maxMaterial = 100
	maxNotes    = 1000
)

var (
	ErrNotFound        = errors.New("order not found")
	ErrNotOpen         = errors.New("order is not open")
	ErrUnknownCustomer = errors.New("unknown customer")
)

// Haul is what an order, and a schedule's template, asks for. The field names
// are those of job creation.
type Haul struct {
	CustomerID   uuid.UUID `json:"customer_id"`
	Pickup       string    `json:"pickup"`
	PickupLat    *float64  `json:"pickup_lat,omitempty"`
	PickupLng    *float64  `json:"pickup_lng,omitempty"`
	Dropoff      string    `json:"dropoff"`
	DropoffLat   *float64  `json:"dropoff_lat,omitempty"`
	DropoffLng   *float64  `json:"dropoff_lng,omitempty"`
	Material     string    `json:"material,omitempty"`
	Notes        string    `json:"notes,omitempty"`
	LoadsOrdered int       `json:"loads_ordered"`
}

// invalid trims the text fields and says what is wrong, or "".
func (h *Haul) invalid() string {
	h.Pickup, h.Dropoff = strings.TrimSpace(h.Pickup), strings.TrimSpace(h.Dropoff)
	h.Material, h.Notes = strings.TrimSpace(h.Material), strings.TrimSpace(h.Notes)
	long := func(s string, n int) bool { return utf8.RuneCountInString(s) > n }
	switch {
	case h.CustomerID == uuid.Nil || h.Pickup == "" || h.Dropoff == "":
		return "customer_id, pickup, dropoff required"
	case h.LoadsOrdered < 1 || h.LoadsOrdered > maxLoads:
		return "loads_ordered must be 1 to 200"
	case long(h.Pickup, maxPlace) || long(h.Dropoff, maxPlace):
		return "pickup and dropoff must be at most 500 characters"
	case long(h.Material, maxMaterial):
		return "material must be at most 100 characters"
	case long(h.Notes, maxNotes):
		return "notes must be at most 1000 characters"
	case !validCoord(h.PickupLat, h.PickupLng) || !validCoord(h.DropoffLat, h.DropoffLng):
		return "coordinates out of range"
	}
	return ""
}

func validCoord(lat, lng *float64) bool {
	if lat == nil && lng == nil {
		return true
	}
	if lat == nil || lng == nil {
		return false
	}
	return *lat >= -90 && *lat <= 90 && *lng >= -180 && *lng <= 180
}

type CreateInput struct {
	Haul
	// ScheduledAt is when the loads are due; now if omitted.
	ScheduledAt time.Time `json:"scheduled_at"`
}

// Load is one job of an order.
type Load struct {
	ID         uuid.UUID   `json:"id"`
	LoadNumber int         `json:"load_number"`
	Status     jobs.Status `json:"status"`
	DriverID   *uuid.UUID  `json:"driver_id"`
}

type Order struct {
	ID uuid.UUID `json:"id"`
	Haul
	ScheduledAt    time.Time  `json:"scheduled_at"`
	Status         string     `json:"status"`
	ScheduleID     *uuid.UUID `json:"schedule_id,omitempty"`
	LoadsCompleted int        `json:"loads_completed"`
	LoadsActive    int        `json:"loads_active"`
	LoadsPending   int        `json:"loads_pending"`
	LoadsCancelled int        `json:"loads_cancelled"`
	CreatedAt      time.Time  `json:"created_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
	// Jobs is filled when one order is read.
	Jobs []Load `json:"jobs,omitempty"`
}

type ListFilter struct {
	Status     string
	CustomerID *uuid.UUID
	Limit      int
	Cursor     cursor.Cursor
}

type Page struct {
	Orders []Order
	Next   cursor.Cursor
}

type Repo struct {
	pool *pgxpool.Pool
}

func NewRepo(pool *pgxpool.Pool) *Repo { return &Repo{pool: pool} }

// orderView counts loads by where they stand: pending ones need a dispatcher,
// active ones are with a driver.
const orderView = `SELECT o.id, o.customer_id, o.pickup, o.pickup_lat, o.pickup_lng,
	o.dropoff, o.dropoff_lat, o.dropoff_lng, o.material, o.notes, o.loads_ordered,
	o.scheduled_at, o.status, o.schedule_id, o.created_at, o.updated_at,
	n.completed, n.active, n.pending, n.cancelled
	FROM orders o
	CROSS JOIN LATERAL (SELECT
		count(*) FILTER (WHERE j.status = 'completed') AS completed,
		count(*) FILTER (WHERE j.status IN ('assigned','offered','accepted','en_route','on_site','en_route_dropoff')) AS active,
		count(*) FILTER (WHERE j.status IN ('pending','rejected')) AS pending,
		count(*) FILTER (WHERE j.status = 'cancelled') AS cancelled
		FROM jobs j WHERE j.order_id = o.id) n`

func scan(s interface{ Scan(...any) error }, o *Order) error {
	return s.Scan(&o.ID, &o.CustomerID, &o.Pickup, &o.PickupLat, &o.PickupLng,
		&o.Dropoff, &o.DropoffLat, &o.DropoffLng, &o.Material, &o.Notes, &o.LoadsOrdered,
		&o.ScheduledAt, &o.Status, &o.ScheduleID, &o.CreatedAt, &o.UpdatedAt,
		&o.LoadsCompleted, &o.LoadsActive, &o.LoadsPending, &o.LoadsCancelled)
}

// Get reads an order with its loads.
func (r *Repo) Get(ctx context.Context, id uuid.UUID) (Order, error) {
	var o Order
	err := scan(r.pool.QueryRow(ctx, orderView+` WHERE o.id = $1`, id), &o)
	if errors.Is(err, pgx.ErrNoRows) {
		return Order{}, ErrNotFound
	}
	if err != nil {
		return Order{}, fmt.Errorf("select order: %w", err)
	}
	rows, err := r.pool.Query(ctx,
		`SELECT id, load_number, status, driver_id FROM jobs WHERE order_id = $1 ORDER BY load_number`, id)
	if err != nil {
		return Order{}, fmt.Errorf("order loads: %w", err)
	}
	o.Jobs, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (Load, error) {
		var l Load
		err := row.Scan(&l.ID, &l.LoadNumber, &l.Status, &l.DriverID)
		return l, err
	})
	if err != nil {
		return Order{}, fmt.Errorf("scan order loads: %w", err)
	}
	return o, nil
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
	rows, err := r.pool.Query(ctx, orderView+`
		WHERE ($1 = '' OR o.status = $1)
		  AND ($2::uuid IS NULL OR o.customer_id = $2)
		  AND ($3::timestamptz IS NULL
		       OR o.created_at < $3::timestamptz
		       OR (o.created_at = $3::timestamptz AND o.id < $4::uuid))
		ORDER BY o.created_at DESC, o.id DESC
		LIMIT $5
	`, f.Status, f.CustomerID, at, id, limit+1)
	if err != nil {
		return Page{}, fmt.Errorf("list orders: %w", err)
	}
	defer rows.Close()
	out := []Order{}
	for rows.Next() {
		var o Order
		if err := scan(rows, &o); err != nil {
			return Page{}, fmt.Errorf("scan order: %w", err)
		}
		out = append(out, o)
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
	return Page{Orders: out, Next: next}, nil
}

// insertTx adds an order. created is false when its schedule already has one
// for runDate.
func (r *Repo) insertTx(ctx context.Context, tx pgx.Tx, id uuid.UUID, in CreateInput, scheduleID *uuid.UUID, runDate *time.Time) (created bool, err error) {
	tag, err := tx.Exec(ctx, `
		INSERT INTO orders (id, customer_id, pickup, pickup_lat, pickup_lng, dropoff, dropoff_lat, dropoff_lng,
			material, notes, loads_ordered, scheduled_at, schedule_id, run_date)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)
		ON CONFLICT (schedule_id, run_date) DO NOTHING
	`, id, in.CustomerID, in.Pickup, in.PickupLat, in.PickupLng, in.Dropoff, in.DropoffLat, in.DropoffLng,
		in.Material, in.Notes, in.LoadsOrdered, in.ScheduledAt, scheduleID, runDate)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23503" {
		return false, ErrUnknownCustomer
	}
	if err != nil {
		return false, fmt.Errorf("insert order: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

type Service struct {
	repo  *Repo
	pool  *pgxpool.Pool
	audit *audit.Recorder
	jobs  *jobs.Service
}

func NewService(repo *Repo, pool *pgxpool.Pool, rec *audit.Recorder, js *jobs.Service) *Service {
	return &Service{repo: repo, pool: pool, audit: rec, jobs: js}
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

// createTx adds the order and its jobs. created is false, and nothing is
// written, when the schedule already ran that day.
func (s *Service) createTx(ctx context.Context, tx pgx.Tx, in CreateInput, scheduleID *uuid.UUID, runDate *time.Time) (uuid.UUID, bool, error) {
	id := uuid.New()
	created, err := s.repo.insertTx(ctx, tx, id, in, scheduleID, runDate)
	if err != nil || !created {
		return uuid.Nil, false, err
	}
	var material *string
	if in.Material != "" {
		material = &in.Material
	}
	for n := 1; n <= in.LoadsOrdered; n++ {
		if _, err := s.jobs.CreateInTx(ctx, tx, jobs.CreateInput{
			CustomerID: in.CustomerID,
			Pickup:     in.Pickup, PickupLat: in.PickupLat, PickupLng: in.PickupLng,
			Dropoff: in.Dropoff, DropoffLat: in.DropoffLat, DropoffLng: in.DropoffLng,
			ScheduledAt: in.ScheduledAt,
			OrderID:     &id, LoadNumber: &n, Material: material, LoadsOrdered: in.LoadsOrdered,
		}); err != nil {
			return uuid.Nil, false, err
		}
	}
	if err := s.audit.WriteTx(ctx, tx, audit.Entry{
		Action: "order.create", Resource: "order", ResourceID: id, After: in,
	}); err != nil {
		return uuid.Nil, false, err
	}
	return id, true, nil
}

func (s *Service) Create(ctx context.Context, in CreateInput) (Order, error) {
	if in.ScheduledAt.IsZero() {
		in.ScheduledAt = time.Now().UTC()
	}
	var id uuid.UUID
	err := s.withTx(ctx, func(tx pgx.Tx) error {
		var err error
		id, _, err = s.createTx(ctx, tx, in, nil, nil)
		return err
	})
	if err != nil {
		return Order{}, err
	}
	return s.repo.Get(ctx, id)
}

func (s *Service) Get(ctx context.Context, id uuid.UUID) (Order, error) {
	return s.repo.Get(ctx, id)
}

func (s *Service) List(ctx context.Context, f ListFilter) (Page, error) {
	return s.repo.List(ctx, f)
}

// Cancel cancels an open order and its loads that have not started. Loads under
// way run to their end.
func (s *Service) Cancel(ctx context.Context, id uuid.UUID, why jobs.Why) (Order, error) {
	err := s.withTx(ctx, func(tx pgx.Tx) error {
		// Jobs before the order, as every status change locks them.
		rows, err := tx.Query(ctx,
			`SELECT id, status FROM jobs WHERE order_id = $1 ORDER BY id FOR UPDATE`, id)
		if err != nil {
			return fmt.Errorf("lock loads: %w", err)
		}
		var open []uuid.UUID
		var jobID uuid.UUID
		var status jobs.Status
		if _, err := pgx.ForEachRow(rows, []any{&jobID, &status}, func() error {
			if notStarted(status) {
				open = append(open, jobID)
			}
			return nil
		}); err != nil {
			return fmt.Errorf("scan loads: %w", err)
		}
		var current string
		err = tx.QueryRow(ctx, `SELECT status FROM orders WHERE id = $1 FOR UPDATE`, id).Scan(&current)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("lock order: %w", err)
		}
		switch current {
		case StatusCancelled:
			return nil
		case StatusCompleted:
			return ErrNotOpen
		}
		if _, err := tx.Exec(ctx,
			`UPDATE orders SET status = 'cancelled', updated_at = now() WHERE id = $1`, id); err != nil {
			return fmt.Errorf("cancel order: %w", err)
		}
		for _, jobID := range open {
			if err := s.jobs.CancelInTx(ctx, tx, jobID, why); err != nil {
				return err
			}
		}
		return s.audit.WriteTx(ctx, tx, audit.Entry{
			Action: "order.cancel", Resource: "order", ResourceID: id,
			Metadata: map[string]any{"reason": why.Reason, "loads_cancelled": len(open)},
		})
	})
	if err != nil {
		return Order{}, err
	}
	return s.repo.Get(ctx, id)
}

// notStarted reports whether no driver has set off on the load.
func notStarted(s jobs.Status) bool {
	switch s {
	case jobs.StatusPending, jobs.StatusAssigned, jobs.StatusOffered, jobs.StatusRejected, jobs.StatusAccepted:
		return true
	}
	return false
}
