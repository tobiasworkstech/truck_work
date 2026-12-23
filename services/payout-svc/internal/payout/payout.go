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
	"github.com/tobiasworkstech/truck_work/pkg/payments"
)

var (
	ErrNotFound       = errors.New("payout not found")
	ErrInvalidStatus  = errors.New("invalid status transition")
	ErrAlreadyExists  = errors.New("payout already exists for this job")
	ErrJobUnknown     = errors.New("job not found")
	ErrDriverMismatch = errors.New("driver is not assigned to this job")
	ErrReassigned     = errors.New("the job was reassigned")
	// Money sent for a job under way could not move if it were reassigned.
	ErrJobNotCompleted = errors.New("the job is not completed")
	ErrNothingToPay    = errors.New("nothing to pay")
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
	// Kind is "job", or "expenses" for a payout that only pays expenses.
	Kind string `json:"kind"`
	// ExpensesCents is the approved expenses it pays; TotalCents, amount plus
	// expenses, is what is transferred.
	ExpensesCents int64 `json:"expenses_cents"`
	TotalCents    int64 `json:"total_cents"`
	// A suggested waiting charge for staff; never part of Amount, and never
	// sent to drivers.
	DetentionMinutes        *int   `json:"detention_minutes,omitempty"`
	DetentionSuggestedCents *int64 `json:"detention_suggested_cents,omitempty"`
	// Payable: this caller may start a payment now. Payment is the newest
	// attempt. Both are filled by the handler, only with a payment provider.
	Payable bool           `json:"payable"`
	Payment *payments.Info `json:"payment,omitempty"`
	// AwaitingCompletion: with a payment provider, the payout cannot be paid
	// until its job is completed.
	AwaitingCompletion bool `json:"awaiting_completion,omitempty"`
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
	// HideReassigned leaves out unpaid payouts of jobs taken from the driver.
	HideReassigned bool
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

const selectCols = `id, driver_id, job_id, amount, status, created_at, updated_at, paid_at,
	detention_minutes, detention_suggested_cents, kind`

func scan(row pgx.Row, p *Payout) error {
	return row.Scan(&p.ID, &p.DriverID, &p.JobID, &p.Amount, &p.Status, &p.CreatedAt, &p.UpdatedAt, &p.PaidAt,
		&p.DetentionMinutes, &p.DetentionSuggestedCents, &p.Kind)
}

type querier interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}

// fillTotals sets ExpensesCents and TotalCents. It is a statement of its own on
// purpose: run after the payout row is locked, it sees an expense attached by
// whoever held the lock before.
func fillTotals(ctx context.Context, db querier, payouts ...*Payout) error {
	if len(payouts) == 0 {
		return nil
	}
	ids := make([]uuid.UUID, len(payouts))
	for i, p := range payouts {
		ids[i] = p.ID
	}
	rows, err := db.Query(ctx, `SELECT payout_id, sum(amount_cents)::bigint FROM expenses
		WHERE payout_id = ANY($1) GROUP BY payout_id`, ids)
	if err != nil {
		return fmt.Errorf("payout expenses: %w", err)
	}
	defer rows.Close()
	sums := map[uuid.UUID]int64{}
	for rows.Next() {
		var id uuid.UUID
		var cents int64
		if err := rows.Scan(&id, &cents); err != nil {
			return fmt.Errorf("payout expenses: %w", err)
		}
		sums[id] = cents
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("payout expenses: %w", err)
	}
	for _, p := range payouts {
		p.ExpensesCents = sums[p.ID]
		p.TotalCents = payments.Cents(p.Amount) + p.ExpensesCents
	}
	return nil
}

func (r *Repo) createTx(ctx context.Context, tx pgx.Tx, p Payout) error {
	q := `INSERT INTO payouts (id, driver_id, job_id, amount, status, created_at, updated_at)
	      VALUES ($1, $2, $3, $4, $5, $6, $7)`
	_, err := tx.Exec(ctx, q, p.ID, p.DriverID, p.JobID, p.Amount, p.Status, p.CreatedAt, p.UpdatedAt)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		// payouts_one_job_payout: a payout (manual or auto-drafted) for
		// this job already exists; surface as a clean conflict, not a 500.
		return ErrAlreadyExists
	}
	return err
}

// UpsertJobDriver merges the job→driver projection as jobs.assigned /
// jobs.completed events arrive. seq orders them: an event older than one
// applied changes nothing, so redelivery cannot restore an earlier driver.
// applied reports whether this one counted.
func (r *Repo) UpsertJobDriver(ctx context.Context, jobID, driverID uuid.UUID, seq int64) (applied bool, err error) {
	q := `INSERT INTO payout_job_drivers AS d (job_id, driver_id, seq, released, updated_at)
	      VALUES ($1, $2, $3, false, now())
	      ON CONFLICT (job_id) DO UPDATE SET driver_id = EXCLUDED.driver_id, seq = EXCLUDED.seq,
	          released = false, completed = d.completed AND d.driver_id = EXCLUDED.driver_id, updated_at = now()
	      WHERE EXCLUDED.seq >= d.seq`
	tag, err := r.pool.Exec(ctx, q, jobID, driverID, seq)
	if err != nil {
		return false, fmt.Errorf("upsert job driver: %w", err)
	}
	return tag.RowsAffected() > 0, nil
}

// MarkJobCompleted records that driverID completed the job. Completion is
// final in dispatch-svc, so it applies whatever came before.
func (r *Repo) MarkJobCompleted(ctx context.Context, jobID, driverID uuid.UUID, seq int64) error {
	_, err := r.pool.Exec(ctx, `
		INSERT INTO payout_job_drivers AS d (job_id, driver_id, seq, released, completed, updated_at)
		VALUES ($1, $2, $3, false, true, now())
		ON CONFLICT (job_id) DO UPDATE SET driver_id = EXCLUDED.driver_id,
		    seq = GREATEST(d.seq, EXCLUDED.seq), released = false, completed = true, updated_at = now()`,
		jobID, driverID, seq)
	if err != nil {
		return fmt.Errorf("mark job completed: %w", err)
	}
	return nil
}

// ReleaseJobDriver records that the job was taken from previous.
func (r *Repo) ReleaseJobDriver(ctx context.Context, jobID, previous uuid.UUID, seq int64) error {
	_, err := r.pool.Exec(ctx, `
		INSERT INTO payout_job_drivers AS d (job_id, driver_id, seq, released, updated_at)
		VALUES ($1, $2, $3, true, now())
		ON CONFLICT (job_id) DO UPDATE SET seq = EXCLUDED.seq, released = true, completed = false, updated_at = now()
		WHERE EXCLUDED.seq >= d.seq`, jobID, previous, seq)
	if err != nil {
		return fmt.Errorf("release job driver: %w", err)
	}
	return nil
}

// jobDriver returns who has the job; released means nobody does.
func jobDriver(ctx context.Context, db interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, jobID uuid.UUID) (driverID uuid.UUID, released bool, err error) {
	err = db.QueryRow(ctx,
		`SELECT driver_id, released FROM payout_job_drivers WHERE job_id = $1`, jobID,
	).Scan(&driverID, &released)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, false, ErrJobUnknown
	}
	if err != nil {
		return uuid.Nil, false, fmt.Errorf("get job driver: %w", err)
	}
	return driverID, released, nil
}

func (r *Repo) GetJobDriver(ctx context.Context, jobID uuid.UUID) (uuid.UUID, error) {
	driverID, released, err := jobDriver(ctx, r.pool, jobID)
	if err == nil && released {
		return uuid.Nil, ErrDriverMismatch
	}
	return driverID, err
}

// reassigned reports whether an unpaid payout's job has been taken from its
// driver.
func (r *Repo) reassigned(ctx context.Context, db interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, p Payout) (bool, error) {
	// Money paid or under way stays with its driver, and so does an expenses
	// payout.
	if p.JobID == nil || p.Kind == KindExpenses || p.Status == StatusPaid || p.Status == payments.StatusProcessing {
		return false, nil
	}
	driverID, released, err := jobDriver(ctx, db, *p.JobID)
	if errors.Is(err, ErrJobUnknown) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return released || driverID != p.DriverID, nil
}

// settleCompletedJob points the job's one payout at the driver who completed
// it and records the suggested waiting charge. A payout drafted earlier for
// another driver goes back to draft, so staff confirm the amount again; one
// paid or being paid is left as it is. The caller then settles the expenses.
func (r *Repo) settleCompletedJob(ctx context.Context, tx pgx.Tx, jobID, driverID uuid.UUID, minutes *int, cents *int64) error {
	// First, so that a payment failing right now sees it (see Released).
	if _, err := tx.Exec(ctx,
		`UPDATE payout_job_drivers SET completed = true WHERE job_id = $1 AND driver_id = $2`, jobID, driverID); err != nil {
		return fmt.Errorf("mark job completed: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE payouts SET driver_id = $2, status = 'draft', updated_at = now()
		WHERE job_id = $1 AND kind = 'job' AND driver_id <> $2 AND status IN ('draft','pending')`, jobID, driverID); err != nil {
		return fmt.Errorf("move payout: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE payouts SET detention_minutes = $3, detention_suggested_cents = $4
		WHERE job_id = $1 AND kind = 'job' AND driver_id = $2`, jobID, driverID, minutes, cents); err != nil {
		return fmt.Errorf("store suggestion: %w", err)
	}
	return nil
}

// SettleCompletedJob applies a completion to the job's payouts and expenses.
func (s *Service) SettleCompletedJob(ctx context.Context, jobID, driverID uuid.UUID, minutes *int, cents *int64) error {
	return s.withTx(ctx, func(tx pgx.Tx) error {
		if err := lockJob(ctx, tx, jobID); err != nil {
			return err
		}
		if err := s.repo.settleCompletedJob(ctx, tx, jobID, driverID, minutes, cents); err != nil {
			return err
		}
		return settleExpenses(ctx, tx, jobID)
	})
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
	return p, fillTotals(ctx, tx, &p)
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
	return p, fillTotals(ctx, tx, &p)
}

func (r *Repo) List(ctx context.Context, f ListFilter) (Page, error) {
	limit := f.Limit
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	q := `SELECT ` + selectCols + ` FROM payouts
	      WHERE ($1::uuid IS NULL OR driver_id = $1)
	        -- A driver is told a returned payment is simply not paid yet.
	        AND ($2::text IS NULL
	             OR (status = $2 AND NOT ($6::bool AND status = 'payment_returned'))
	             OR ($6::bool AND $2 = 'pending' AND status = 'payment_returned'))
	        AND (NOT $6::bool OR kind = 'expenses' OR status IN ('paid','processing') OR NOT EXISTS (
	             SELECT 1 FROM payout_job_drivers d WHERE d.job_id = payouts.job_id
	                AND (d.released OR d.driver_id <> payouts.driver_id)))
	        AND ($3::timestamptz IS NULL
	             OR created_at < $3::timestamptz
	             OR (created_at = $3::timestamptz AND id < $4::uuid))
	      ORDER BY created_at DESC, id DESC
	      LIMIT $5`
	rows, err := r.pool.Query(ctx, q,
		f.DriverID, f.Status,
		nullableCursorTime(f.Cursor), nullableCursorID(f.Cursor),
		limit+1, f.HideReassigned,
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
	rows.Close()
	refs := make([]*Payout, len(payouts))
	for i := range payouts {
		refs[i] = &payouts[i]
	}
	if err := fillTotals(ctx, r.pool, refs...); err != nil {
		return Page{}, err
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

// createFromJobTx inserts a draft payout for a completed job, idempotent on
// job_id: false if the job already has its payout.
func (r *Repo) createFromJobTx(ctx context.Context, tx pgx.Tx, p Payout) (bool, error) {
	q := `INSERT INTO payouts (id, driver_id, job_id, amount, status, created_at, updated_at)
	      VALUES ($1, $2, $3, $4, $5, $6, $7)
	      ON CONFLICT (job_id) WHERE kind = 'job' DO NOTHING`
	tag, err := tx.Exec(ctx, q, p.ID, p.DriverID, p.JobID, p.Amount, p.Status, p.CreatedAt, p.UpdatedAt)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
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
	return p, fillTotals(ctx, r.pool, &p)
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
		Kind:      KindJob,
		CreatedAt: now,
		UpdatedAt: now,
	}
	created := false
	err = s.withTx(ctx, func(tx pgx.Tx) error {
		if err := lockJob(ctx, tx, jid); err != nil {
			return err
		}
		if created, err = s.repo.createFromJobTx(ctx, tx, p); err != nil {
			return err
		}
		// Also on a repeat: it finishes whatever is left to attach.
		return settleExpenses(ctx, tx, jid)
	})
	if err != nil {
		return Payout{}, err
	}
	if !created {
		return Payout{}, ErrAlreadyExists
	}
	return s.repo.Get(ctx, p.ID)
}

// HiddenFromDriver reports whether a payout belongs to a job the driver lost.
func (s *Service) HiddenFromDriver(ctx context.Context, p Payout) (bool, error) {
	return s.repo.reassigned(ctx, s.pool, p)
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
	err = s.withTx(ctx, func(tx pgx.Tx) error {
		if in.JobID != nil {
			if err := lockJob(ctx, tx, *in.JobID); err != nil {
				return err
			}
		}
		if err := s.repo.createTx(ctx, tx, p); err != nil {
			return err
		}
		if in.JobID != nil {
			return settleExpenses(ctx, tx, *in.JobID)
		}
		return nil
	})
	if err != nil {
		return Payout{}, fmt.Errorf("create payout: %w", err)
	}
	return s.repo.Get(ctx, p.ID)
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
	return s.MarkPaidExpecting(ctx, id, nil)
}

// MarkPaidExpecting is MarkPaid that refuses, under the same lock, when the
// caller confirmed another amount than the payout holds.
func (s *Service) MarkPaidExpecting(ctx context.Context, id uuid.UUID, expectedCents *int64) (Payout, error) {
	var updated Payout
	err := s.withTx(ctx, func(tx pgx.Tx) error {
		p, err := s.repo.GetForUpdateTx(ctx, tx, id)
		if err != nil {
			return err
		}
		if expectedCents != nil && *expectedCents != p.TotalCents {
			return payments.ErrAmountChanged
		}
		if p.Status == StatusPaid {
			updated = p
			return nil
		}
		if p.Status != StatusPending {
			return ErrInvalidStatus
		}
		if moved, err := s.repo.reassigned(ctx, tx, p); err != nil {
			return err
		} else if moved {
			return ErrReassigned
		}
		if p.TotalCents <= 0 {
			return ErrNothingToPay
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
		return s.publishPaid(ctx, tx, u)
	})
	if err != nil {
		return Payout{}, err
	}
	return updated, nil
}

func (s *Service) publishPaid(ctx context.Context, tx pgx.Tx, p Payout) error {
	jobID := ""
	if p.JobID != nil {
		jobID = p.JobID.String()
	}
	paidAt := time.Now().UTC()
	if p.PaidAt != nil {
		paidAt = *p.PaidAt
	}
	return s.pub.PublishWithTx(ctx, tx, events.SubjectPayoutPaid, events.PayoutPaid{
		PayoutID:      p.ID.String(),
		JobID:         jobID,
		DriverID:      p.DriverID.String(),
		Amount:        float64(p.TotalCents) / 100,
		ExpensesCents: p.ExpensesCents,
		PaidAt:        paidAt,
	})
}
