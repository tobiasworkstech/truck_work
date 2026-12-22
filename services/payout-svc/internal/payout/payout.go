package payout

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

var (
	ErrNotFound       = errors.New("payout not found")
	ErrInvalidStatus  = errors.New("invalid status transition")
	ErrAlreadyExists  = errors.New("payout already exists for this job")
	ErrJobUnknown     = errors.New("job not found")
	ErrDriverMismatch = errors.New("driver is not assigned to this job")
)

const (
	StatusDraft     = "draft"
	StatusPending   = "pending"
	StatusPaid      = "paid"
	StatusCancelled = "cancelled"
)

type Payout struct {
	ID        uuid.UUID  `json:"id"`
	DriverID  uuid.UUID  `json:"driver_id"`
	JobID     *uuid.UUID `json:"job_id"`
	Amount    float64    `json:"amount"`
	Status    string     `json:"status"`
	CreatedAt time.Time  `json:"created_at"`
	UpdatedAt time.Time  `json:"updated_at"`
	PaidAt    *time.Time `json:"paid_at,omitempty"`
}

type CreateInput struct {
	DriverID string     `json:"driver_id"`
	JobID    *uuid.UUID `json:"job_id"`
	Amount   float64    `json:"amount"`
}

type UpdateInput struct {
	Amount *float64 `json:"amount"`
	Status *string  `json:"status"`
}

type ListFilter struct {
	DriverID *uuid.UUID
	Status   *string
	Limit    int
	Cursor   cursor.Cursor
}

type Page struct {
	Payouts []Payout
	Next    cursor.Cursor
}

type Repo struct {
	pool *pgxpool.Pool
}

func NewRepo(pool *pgxpool.Pool) *Repo {
	return &Repo{pool: pool}
}

const selectCols = `id, driver_id, job_id, amount, status, created_at, updated_at, paid_at`

func scan(row pgx.Row, p *Payout) error {
	return row.Scan(&p.ID, &p.DriverID, &p.JobID, &p.Amount, &p.Status, &p.CreatedAt, &p.UpdatedAt, &p.PaidAt)
}

func (r *Repo) Create(ctx context.Context, p Payout) error {
	q := `INSERT INTO payouts (id, driver_id, job_id, amount, status, created_at, updated_at)
	      VALUES ($1, $2, $3, $4, $5, $6, $7)`
	_, err := r.pool.Exec(ctx, q, p.ID, p.DriverID, p.JobID, p.Amount, p.Status, p.CreatedAt, p.UpdatedAt)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		// payouts_job_id_unique — a payout (manual or auto-drafted) for
		// this job already exists; surface as a clean conflict, not a 500.
		return ErrAlreadyExists
	}
	return err
}

// UpsertJobDriver merges the job→driver projection as jobs.assigned /
// jobs.completed events arrive (latest assignment wins — reassignment
// just overwrites).
func (r *Repo) UpsertJobDriver(ctx context.Context, jobID, driverID uuid.UUID) error {
	q := `INSERT INTO payout_job_drivers (job_id, driver_id, updated_at)
	      VALUES ($1, $2, now())
	      ON CONFLICT (job_id) DO UPDATE SET driver_id = EXCLUDED.driver_id, updated_at = now()`
	if _, err := r.pool.Exec(ctx, q, jobID, driverID); err != nil {
		return fmt.Errorf("upsert job driver: %w", err)
	}
	return nil
}

func (r *Repo) GetJobDriver(ctx context.Context, jobID uuid.UUID) (uuid.UUID, error) {
	var driverID uuid.UUID
	err := r.pool.QueryRow(ctx,
		`SELECT driver_id FROM payout_job_drivers WHERE job_id = $1`, jobID,
	).Scan(&driverID)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, ErrJobUnknown
	}
	if err != nil {
		return uuid.Nil, fmt.Errorf("get job driver: %w", err)
	}
	return driverID, nil
}

// GetForUpdateTx fetches a payout with a row-level lock so the
// caller's read-modify-write sequence is safe against concurrent
// MarkPaid invocations. Returns ErrNotFound when the row is absent.
func (r *Repo) GetForUpdateTx(ctx context.Context, tx pgx.Tx, id uuid.UUID) (Payout, error) {
	q := `SELECT ` + selectCols + ` FROM payouts WHERE id = $1 FOR UPDATE`
	var p Payout
	if err := scan(tx.QueryRow(ctx, q, id), &p); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return p, ErrNotFound
		}
		return p, err
	}
	return p, nil
}

// UpdateAmountStatusTx is the tx-aware sibling used by Service.MarkPaid
// so the outbox enqueue commits atomically with the data update.
func (r *Repo) UpdateAmountStatusTx(ctx context.Context, tx pgx.Tx, id uuid.UUID, amount *float64, status *string) (Payout, error) {
	q := `UPDATE payouts
	      SET amount     = COALESCE($2, amount),
	          status     = COALESCE($3, status),
	          paid_at    = CASE WHEN COALESCE($3, status) = 'paid' AND paid_at IS NULL THEN NOW() ELSE paid_at END,
	          updated_at = NOW()
	      WHERE id = $1
	      RETURNING ` + selectCols
	var p Payout
	if err := scan(tx.QueryRow(ctx, q, id, amount, status), &p); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return p, ErrNotFound
		}
		return p, err
	}
	return p, nil
}

func (r *Repo) List(ctx context.Context, f ListFilter) (Page, error) {
	limit := f.Limit
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	q := `SELECT ` + selectCols + ` FROM payouts
	      WHERE ($1::uuid IS NULL OR driver_id = $1)
	        AND ($2::text IS NULL OR status = $2)
	        AND ($3::timestamptz IS NULL
	             OR created_at < $3::timestamptz
	             OR (created_at = $3::timestamptz AND id < $4::uuid))
	      ORDER BY created_at DESC, id DESC
	      LIMIT $5`
	rows, err := r.pool.Query(ctx, q,
		f.DriverID, f.Status,
		nullableCursorTime(f.Cursor), nullableCursorID(f.Cursor),
		limit+1,
	)
	if err != nil {
		return Page{}, err
	}
	defer rows.Close()

	payouts := []Payout{}
	for rows.Next() {
		var p Payout
		if err := scan(rows, &p); err != nil {
			return Page{}, err
		}
		payouts = append(payouts, p)
	}
	if err := rows.Err(); err != nil {
		return Page{}, err
	}
	var next cursor.Cursor
	if len(payouts) > limit {
		last := payouts[limit-1]
		payouts = payouts[:limit]
		next = cursor.FromRow(last.CreatedAt, last.ID)
	}
	return Page{Payouts: payouts, Next: next}, nil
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

// CreateFromJob inserts a draft payout for a completed job, idempotent on job_id.
// Returns ErrAlreadyExists if a payout for this job_id already exists.
func (r *Repo) CreateFromJob(ctx context.Context, p Payout) error {
	q := `INSERT INTO payouts (id, driver_id, job_id, amount, status, created_at, updated_at)
	      VALUES ($1, $2, $3, $4, $5, $6, $7)
	      ON CONFLICT (job_id) DO NOTHING`
	tag, err := r.pool.Exec(ctx, q, p.ID, p.DriverID, p.JobID, p.Amount, p.Status, p.CreatedAt, p.UpdatedAt)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrAlreadyExists
	}
	return nil
}

func (r *Repo) Get(ctx context.Context, id uuid.UUID) (Payout, error) {
	q := `SELECT ` + selectCols + ` FROM payouts WHERE id = $1`
	var p Payout
	if err := scan(r.pool.QueryRow(ctx, q, id), &p); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return p, ErrNotFound
		}
		return p, err
	}
	return p, nil
}

func (r *Repo) UpdateAmountStatus(ctx context.Context, id uuid.UUID, amount *float64, status *string) (Payout, error) {
	q := `UPDATE payouts
	      SET amount     = COALESCE($2, amount),
	          status     = COALESCE($3, status),
	          paid_at    = CASE WHEN COALESCE($3, status) = 'paid' AND paid_at IS NULL THEN NOW() ELSE paid_at END,
	          updated_at = NOW()
	      WHERE id = $1
	      RETURNING ` + selectCols
	var p Payout
	if err := scan(r.pool.QueryRow(ctx, q, id, amount, status), &p); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return p, ErrNotFound
		}
		return p, err
	}
	return p, nil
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

func (s *Service) List(ctx context.Context, f ListFilter) (Page, error) {
	return s.repo.List(ctx, f)
}

func (s *Service) Get(ctx context.Context, id uuid.UUID) (Payout, error) {
	return s.repo.Get(ctx, id)
}

// CreateFromJob is invoked by the jobs.completed consumer.
// Amount defaults to 0 and admin must call SetAmount via PUT before MarkPaid.
// Real rate calculation (per-mile / per-hour / rate-card) is a follow-up.
func (s *Service) CreateFromJob(ctx context.Context, jobID, driverID string) (Payout, error) {
	did, err := uuid.Parse(driverID)
	if err != nil {
		return Payout{}, fmt.Errorf("invalid driver_id: %w", err)
	}
	jid, err := uuid.Parse(jobID)
	if err != nil {
		return Payout{}, fmt.Errorf("invalid job_id: %w", err)
	}
	now := time.Now().UTC()
	p := Payout{
		ID:        uuid.New(),
		DriverID:  did,
		JobID:     &jid,
		Amount:    0,
		Status:    StatusDraft,
		CreatedAt: now,
		UpdatedAt: now,
	}
	if err := s.repo.CreateFromJob(ctx, p); err != nil {
		return Payout{}, err
	}
	return p, nil
}

func (s *Service) Create(ctx context.Context, in CreateInput) (Payout, error) {
	driverID, err := uuid.Parse(in.DriverID)
	if err != nil {
		return Payout{}, fmt.Errorf("invalid driver_id: %w", err)
	}
	// A manual payout that references a job must name the job's actual
	// assigned driver — the projection is maintained from jobs.assigned
	// / jobs.completed. Job-less payouts (ad-hoc bonuses) skip the check.
	if in.JobID != nil {
		assigned, err := s.repo.GetJobDriver(ctx, *in.JobID)
		if err != nil {
			return Payout{}, err
		}
		if assigned != driverID {
			return Payout{}, ErrDriverMismatch
		}
	}
	now := time.Now().UTC()
	p := Payout{
		ID:        uuid.New(),
		DriverID:  driverID,
		JobID:     in.JobID,
		Amount:    in.Amount,
		Status:    StatusPending,
		CreatedAt: now,
		UpdatedAt: now,
	}
	if err := s.repo.Create(ctx, p); err != nil {
		return Payout{}, fmt.Errorf("create payout: %w", err)
	}
	return p, nil
}

// SetAmount sets the amount on an existing draft and transitions it
// to pending. Used by admins to fill in the rate after a
// job.completed-driven auto-create. Wraps the read-validate-update
// in a tx so the audit row commits atomically with the data change
// and FOR UPDATE prevents a concurrent SetAmount from clobbering.
func (s *Service) SetAmount(ctx context.Context, id uuid.UUID, amount float64) (Payout, error) {
	if amount < 0 {
		return Payout{}, fmt.Errorf("amount cannot be negative")
	}
	var updated Payout
	err := s.withTx(ctx, func(tx pgx.Tx) error {
		before, err := s.repo.GetForUpdateTx(ctx, tx, id)
		if err != nil {
			return err
		}
		if before.Status != StatusDraft && before.Status != StatusPending {
			return ErrInvalidStatus
		}
		pending := StatusPending
		updated, err = s.repo.UpdateAmountStatusTx(ctx, tx, id, &amount, &pending)
		if err != nil {
			return err
		}
		return s.audit.WriteTx(ctx, tx, audit.Entry{
			Action: "payout.set_amount", Resource: "payout",
			ResourceID: id, Before: before, After: updated,
		})
	})
	if err != nil {
		return Payout{}, err
	}
	return updated, nil
}

// MarkPaid transitions a pending payout to paid and emits payouts.paid
// atomically. SELECT ... FOR UPDATE locks the row so two concurrent
// MarkPaid calls can't both observe "pending" and publish twice; the
// outbox enqueue rides the same tx so the data row and the event
// commit together.
func (s *Service) MarkPaid(ctx context.Context, id uuid.UUID) (Payout, error) {
	var updated Payout
	err := s.withTx(ctx, func(tx pgx.Tx) error {
		p, err := s.repo.GetForUpdateTx(ctx, tx, id)
		if err != nil {
			return err
		}
		if p.Status == StatusPaid {
			updated = p
			return nil
		}
		if p.Status != StatusPending {
			return ErrInvalidStatus
		}
		if p.Amount <= 0 {
			return fmt.Errorf("cannot mark paid: amount must be > 0")
		}
		paid := StatusPaid
		u, err := s.repo.UpdateAmountStatusTx(ctx, tx, id, nil, &paid)
		if err != nil {
			return err
		}
		updated = u
		if err := s.audit.WriteTx(ctx, tx, audit.Entry{
			Action: "payout.mark_paid", Resource: "payout",
			ResourceID: id, Before: p, After: u,
		}); err != nil {
			return err
		}
		jobID := ""
		if u.JobID != nil {
			jobID = u.JobID.String()
		}
		paidAt := time.Now().UTC()
		if u.PaidAt != nil {
			paidAt = *u.PaidAt
		}
		return s.pub.PublishWithTx(ctx, tx, events.SubjectPayoutPaid, events.PayoutPaid{
			PayoutID: u.ID.String(),
			JobID:    jobID,
			DriverID: u.DriverID.String(),
			Amount:   u.Amount,
			PaidAt:   paidAt,
		})
	})
	if err != nil {
		return Payout{}, err
	}
	return updated, nil
}
