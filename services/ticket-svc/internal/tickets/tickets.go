package tickets

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/tobiasworkstech/truck_work/pkg/audit"
	"github.com/tobiasworkstech/truck_work/pkg/cursor"
	"github.com/tobiasworkstech/truck_work/pkg/events"
	"github.com/tobiasworkstech/truck_work/pkg/objstore"
)

type Status string

const (
	StatusPending    Status = "pending"
	StatusInProgress Status = "in_progress"
	StatusCompleted  Status = "completed"
)

func (s Status) Valid() bool {
	switch s {
	case StatusPending, StatusInProgress, StatusCompleted:
		return true
	}
	return false
}

var (
	ErrNotFound         = errors.New("ticket not found")
	ErrAlreadyExists    = errors.New("ticket already exists for job")
	ErrAlreadyCompleted = errors.New("ticket is already completed")
)

type Ticket struct {
	ID                   uuid.UUID  `json:"id"`
	JobID                uuid.UUID  `json:"job_id"`
	DriverID             uuid.UUID  `json:"driver_id"`
	CustomerID           *uuid.UUID `json:"customer_id,omitempty"`
	Status               Status     `json:"status"`
	Notes                string     `json:"notes"`
	PhotoKeys            []string   `json:"photo_keys"`
	RouteDistanceMeters  *float64   `json:"route_distance_meters,omitempty"`
	RouteDurationSeconds *float64   `json:"route_duration_seconds,omitempty"`
	RouteSource          string     `json:"route_source,omitempty"`
	RouteProfile         string     `json:"route_profile,omitempty"`
	RouteComputedAt      *time.Time `json:"route_computed_at,omitempty"`
	CreatedAt            time.Time  `json:"created_at"`
	UpdatedAt            time.Time  `json:"updated_at"`
	CompletedAt          *time.Time `json:"completed_at,omitempty"`
	// The customer's review. What was written is for them and staff only.
	ReviewStatus    string     `json:"review_status"`
	DisputedAt      *time.Time `json:"disputed_at,omitempty"`
	DisputeReason   string     `json:"dispute_reason,omitempty"`
	ResolvedNote    string     `json:"resolved_note,omitempty"`
	ResolvedOutcome string     `json:"resolved_outcome,omitempty"`
	ResolvedAt      *time.Time `json:"resolved_at,omitempty"`
	// DriverReleased: the job was taken from DriverID, who has lost access.
	DriverReleased bool `json:"-"`
}

type ListFilter struct {
	Status       Status
	ReviewStatus string
	DriverID     *uuid.UUID
	CustomerID   *uuid.UUID
	Limit        int
	Cursor       cursor.Cursor
	// JobID narrows the list to one job, within the caller's own scope.
	JobID *uuid.UUID
}

type Page struct {
	Tickets []Ticket
	Next    cursor.Cursor
}

type Repo struct {
	pool *pgxpool.Pool
}

func NewRepo(pool *pgxpool.Pool) *Repo {
	return &Repo{pool: pool}
}

const ticketCols = `id, job_id, driver_id, customer_id, status, notes, photo_keys,
	route_distance_meters, route_duration_seconds, route_source, route_profile, route_computed_at,
	created_at, updated_at, completed_at, driver_released,
	review_status, disputed_at, COALESCE(dispute_reason, ''), COALESCE(resolved_note, ''),
	COALESCE(resolved_outcome, ''), resolved_at`

func scanTicket(row pgx.Row) (Ticket, error) {
	var t Ticket
	err := row.Scan(
		&t.ID, &t.JobID, &t.DriverID, &t.CustomerID, &t.Status, &t.Notes, &t.PhotoKeys,
		&t.RouteDistanceMeters, &t.RouteDurationSeconds, &t.RouteSource, &t.RouteProfile, &t.RouteComputedAt,
		&t.CreatedAt, &t.UpdatedAt, &t.CompletedAt, &t.DriverReleased,
		&t.ReviewStatus, &t.DisputedAt, &t.DisputeReason, &t.ResolvedNote, &t.ResolvedOutcome, &t.ResolvedAt,
	)
	return t, err
}

// CreateForJobTx writes a new ticket inside the caller's transaction.
// Service.EnsureForAssignedJob also enqueues a `tickets.created`
// outbox event in the same tx so the event commits atomically.
func (r *Repo) CreateForJobTx(ctx context.Context, tx pgx.Tx, jobID, driverID uuid.UUID, customerID *uuid.UUID, route *RouteEstimate) (Ticket, error) {
	t := Ticket{
		ID:         uuid.New(),
		JobID:      jobID,
		DriverID:   driverID,
		CustomerID: customerID,
		Status:     StatusPending,
		PhotoKeys:  []string{},
	}
	row := tx.QueryRow(ctx, `
		INSERT INTO tickets (
			id, job_id, driver_id, customer_id, status,
			route_distance_meters, route_duration_seconds, route_source, route_profile, route_computed_at
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
		ON CONFLICT (job_id) DO NOTHING
		RETURNING `+ticketCols,
		t.ID,
		t.JobID,
		t.DriverID,
		t.CustomerID,
		t.Status,
		routeDistance(route),
		routeDuration(route),
		routeSource(route),
		routeProfile(route),
		routeComputedAt(route),
	)
	created, err := scanTicket(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return Ticket{}, ErrAlreadyExists
	}
	if err != nil {
		return Ticket{}, fmt.Errorf("insert ticket: %w", err)
	}
	return created, nil
}

func routeDistance(route *RouteEstimate) *float64 {
	if route == nil {
		return nil
	}
	return &route.DistanceMeters
}

func routeDuration(route *RouteEstimate) *float64 {
	if route == nil {
		return nil
	}
	return &route.DurationSeconds
}

func routeSource(route *RouteEstimate) string {
	if route == nil {
		return ""
	}
	return route.Source
}

func routeProfile(route *RouteEstimate) string {
	if route == nil {
		return ""
	}
	return route.Profile
}

func routeComputedAt(route *RouteEstimate) *time.Time {
	if route == nil {
		return nil
	}
	return &route.ComputedAt
}

func (r *Repo) Get(ctx context.Context, id uuid.UUID) (Ticket, error) {
	t, err := scanTicket(r.pool.QueryRow(ctx, `SELECT `+ticketCols+` FROM tickets WHERE id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return Ticket{}, ErrNotFound
	}
	if err != nil {
		return Ticket{}, fmt.Errorf("select ticket: %w", err)
	}
	return t, nil
}

func (r *Repo) List(ctx context.Context, f ListFilter) (Page, error) {
	limit := f.Limit
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := r.pool.Query(ctx, `
		SELECT `+ticketCols+`
		FROM tickets
		WHERE ($1 = '' OR status = $1)
		  AND ($2::uuid IS NULL OR (driver_id = $2 AND NOT driver_released))
		  AND ($3::uuid IS NULL OR customer_id = $3)
		  AND ($4::timestamptz IS NULL
		       OR created_at < $4::timestamptz
		       OR (created_at = $4::timestamptz AND id < $5::uuid))
		  AND ($7 = '' OR review_status = $7)
		  AND ($8::uuid IS NULL OR job_id = $8)
		ORDER BY created_at DESC, id DESC
		LIMIT $6
	`,
		string(f.Status), f.DriverID, f.CustomerID,
		nullableCursorTime(f.Cursor), nullableCursorID(f.Cursor),
		limit+1, f.ReviewStatus, f.JobID,
	)
	if err != nil {
		return Page{}, fmt.Errorf("list tickets: %w", err)
	}
	defer rows.Close()
	out := []Ticket{}
	for rows.Next() {
		t, err := scanTicket(rows)
		if err != nil {
			return Page{}, fmt.Errorf("scan ticket: %w", err)
		}
		out = append(out, t)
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
	return Page{Tickets: out, Next: next}, nil
}

func nullableCursorTime(c cursor.Cursor) any {
	if c.Empty() {
		return nil
	}
	return c.Time
}

func nullableCursorID(c cursor.Cursor) any {
	if c.Empty() {
		return nil
	}
	return c.ID
}

func (r *Repo) AppendPhoto(ctx context.Context, id uuid.UUID, key string) (Ticket, error) {
	return appendPhoto(ctx, r.pool, id, key)
}

func appendPhoto(ctx context.Context, db interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, id uuid.UUID, key string) (Ticket, error) {
	t, err := scanTicket(db.QueryRow(ctx, `
		UPDATE tickets
		SET photo_keys = array_append(photo_keys, $2),
		    status = CASE WHEN status = 'pending' THEN 'in_progress' ELSE status END,
		    updated_at = now()
		WHERE id = $1
		RETURNING `+ticketCols, id, key))
	if errors.Is(err, pgx.ErrNoRows) {
		return Ticket{}, ErrNotFound
	}
	if err != nil {
		return Ticket{}, fmt.Errorf("append photo: %w", err)
	}
	return t, nil
}

// PhotoUpload returns the object stored under an Idempotency-Key, or "" when
// the key has not appended a photo to this ticket.
func (r *Repo) PhotoUpload(ctx context.Context, ticketID, key uuid.UUID) (string, error) {
	var object string
	err := r.pool.QueryRow(ctx,
		`SELECT object_key FROM ticket_photo_uploads WHERE ticket_id = $1 AND key = $2`,
		ticketID, key).Scan(&object)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("select photo upload: %w", err)
	}
	return object, nil
}

// claimPhotoUploadTx records the key. false means it is already taken. A
// concurrent claim of the same key waits here until the first one commits.
func (r *Repo) claimPhotoUploadTx(ctx context.Context, tx pgx.Tx, ticketID, key uuid.UUID, object string) (bool, error) {
	tag, err := tx.Exec(ctx, `
		INSERT INTO ticket_photo_uploads (ticket_id, key, object_key) VALUES ($1, $2, $3)
		ON CONFLICT (ticket_id, key) DO NOTHING
	`, ticketID, key, object)
	if err != nil {
		return false, fmt.Errorf("record photo upload: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

// UpdateNotes overwrites the notes column on a ticket without touching
// status. Used by drivers + admins to checkpoint a note in the middle of
// a trip — otherwise notes would only land via /complete and any text
// the driver typed before tapping "Complete" would be lost on app
// restart.
func (r *Repo) UpdateNotes(ctx context.Context, id uuid.UUID, notes string) (Ticket, error) {
	t, err := scanTicket(r.pool.QueryRow(ctx, `
		UPDATE tickets
		SET notes = $2,
		    updated_at = now()
		WHERE id = $1
		RETURNING `+ticketCols, id, notes))
	if errors.Is(err, pgx.ErrNoRows) {
		return Ticket{}, ErrNotFound
	}
	if err != nil {
		return Ticket{}, fmt.Errorf("update notes: %w", err)
	}
	return t, nil
}

// CompleteTx finalises a ticket inside the caller's transaction so the
// resulting `tickets.completed` outbox event commits atomically with
// the data row.
func (r *Repo) CompleteTx(ctx context.Context, tx pgx.Tx, id uuid.UUID, notes string) (Ticket, error) {
	t, err := scanTicket(tx.QueryRow(ctx, `
		UPDATE tickets
		SET status = 'completed',
		    notes = COALESCE(NULLIF($2, ''), notes),
		    completed_at = now(),
		    updated_at = now()
		WHERE id = $1 AND status <> 'completed'
		RETURNING `+ticketCols, id, notes))
	if errors.Is(err, pgx.ErrNoRows) {
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM tickets WHERE id = $1)`, id).Scan(&exists); err != nil {
			return Ticket{}, fmt.Errorf("complete ticket: %w", err)
		}
		if exists {
			return Ticket{}, ErrAlreadyCompleted
		}
		return Ticket{}, ErrNotFound
	}
	if err != nil {
		return Ticket{}, fmt.Errorf("complete ticket: %w", err)
	}
	return t, nil
}

type Service struct {
	repo    *Repo
	pool    *pgxpool.Pool
	pub     *events.Publisher
	audit   *audit.Recorder
	obj     *objstore.Client
	routing *RoutingClient
}

func NewService(repo *Repo, pool *pgxpool.Pool, pub *events.Publisher, rec *audit.Recorder, obj *objstore.Client, routing *RoutingClient) *Service {
	return &Service{repo: repo, pool: pool, pub: pub, audit: rec, obj: obj, routing: routing}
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

func (s *Service) Get(ctx context.Context, id uuid.UUID) (Ticket, error) {
	return s.repo.Get(ctx, id)
}

func (s *Service) List(ctx context.Context, f ListFilter) (Page, error) {
	return s.repo.List(ctx, f)
}

func (s *Service) EstimateRouteForAssignedJob(
	ctx context.Context,
	driverID string,
	pickup Coordinate,
	dropoff Coordinate,
) (*RouteEstimate, error) {
	if s.routing == nil {
		return nil, nil
	}
	return s.routing.EstimateForAssignedJob(ctx, driverID, pickup, dropoff)
}

// EnsureForAssignedJob gives the job its one ticket and hands it to the driver
// who accepted. seq orders this against other assignments of the job, so a late
// or redelivered event cannot give it back to an earlier driver.
func (s *Service) EnsureForAssignedJob(ctx context.Context, jobID, driverID uuid.UUID, customerID *uuid.UUID, route *RouteEstimate, seq int64) (Ticket, bool, error) {
	var t Ticket
	exists := false
	err := s.withTx(ctx, func(tx pgx.Tx) error {
		current, err := s.repo.applyAssignmentTx(ctx, tx, jobID, &driverID, seq)
		if err != nil {
			return err
		}
		owner := driverID
		if current != nil {
			owner = *current
		}
		t, err = s.repo.CreateForJobTx(ctx, tx, jobID, owner, customerID, route)
		if errors.Is(err, ErrAlreadyExists) {
			exists = true
			return s.repo.syncTicketTx(ctx, tx, jobID)
		}
		if err != nil {
			return err
		}
		if err := s.repo.syncTicketTx(ctx, tx, jobID); err != nil {
			return err
		}
		return s.pub.PublishWithTx(ctx, tx, events.SubjectTicketCreated, events.TicketCreated{
			TicketID: t.ID.String(),
			JobID:    t.JobID.String(),
			DriverID: t.DriverID.String(),
		})
	})
	if err != nil {
		return Ticket{}, false, err
	}
	if exists {
		return Ticket{}, false, nil
	}
	return t, true, nil
}

func (s *Service) AppendPhoto(ctx context.Context, id uuid.UUID, key string) (Ticket, error) {
	return s.repo.AppendPhoto(ctx, id, key)
}

// PhotoUpload returns the object a key already stored, or "".
func (s *Service) PhotoUpload(ctx context.Context, ticketID, key uuid.UUID) (string, error) {
	return s.repo.PhotoUpload(ctx, ticketID, key)
}

// AppendPhotoOnce appends object unless key already appended one. It returns
// the object the key stands for, which differs from object on a repeat.
func (s *Service) AppendPhotoOnce(ctx context.Context, id, key uuid.UUID, object string) (Ticket, string, error) {
	var t Ticket
	first := false
	err := s.withTx(ctx, func(tx pgx.Tx) error {
		var err error
		first, err = s.repo.claimPhotoUploadTx(ctx, tx, id, key, object)
		if err != nil || !first {
			return err
		}
		t, err = appendPhoto(ctx, tx, id, object)
		return err
	})
	if err != nil {
		return Ticket{}, "", err
	}
	if first {
		return t, object, nil
	}
	stored, err := s.repo.PhotoUpload(ctx, id, key)
	if err != nil {
		return Ticket{}, "", err
	}
	t, err = s.repo.Get(ctx, id)
	return t, stored, err
}

func (s *Service) UpdateNotes(ctx context.Context, id uuid.UUID, notes string) (Ticket, error) {
	return s.repo.UpdateNotes(ctx, id, notes)
}

func (s *Service) Complete(ctx context.Context, id uuid.UUID, notes string) (Ticket, error) {
	var t Ticket
	err := s.withTx(ctx, func(tx pgx.Tx) error {
		var err error
		t, err = s.repo.CompleteTx(ctx, tx, id, notes)
		if err != nil {
			return err
		}
		if err := s.audit.WriteTx(ctx, tx, audit.Entry{
			Action: "ticket.complete", Resource: "ticket",
			ResourceID: t.ID, After: t,
		}); err != nil {
			return err
		}
		return s.pub.PublishWithTx(ctx, tx, events.SubjectTicketCompleted, events.TicketCompleted{
			TicketID:  t.ID.String(),
			JobID:     t.JobID.String(),
			DriverID:  t.DriverID.String(),
			PhotoKeys: t.PhotoKeys,
		})
	})
	if err != nil {
		return Ticket{}, err
	}
	return t, nil
}

func (s *Service) GetPhoto(ctx context.Context, id uuid.UUID, index int) (io.ReadCloser, string, int64, error) {
	t, err := s.repo.Get(ctx, id)
	if err != nil {
		return nil, "", 0, err
	}
	if index < 0 || index >= len(t.PhotoKeys) {
		return nil, "", 0, fmt.Errorf("index out of range")
	}
	return s.obj.Get(ctx, t.PhotoKeys[index])
}

func (s *Service) ObjectStore() *objstore.Client { return s.obj }
