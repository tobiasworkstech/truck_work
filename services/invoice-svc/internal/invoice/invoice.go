package invoice

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/tobiasworkstech/truck_work/pkg/audit"
	"github.com/tobiasworkstech/truck_work/pkg/cursor"
	"github.com/tobiasworkstech/truck_work/pkg/events"
	"github.com/tobiasworkstech/truck_work/pkg/payments"
)

var (
	ErrNotFound      = errors.New("invoice not found")
	ErrInvalidStatus = errors.New("invoice cannot be edited in its current status")
	ErrInvalidAmount = errors.New("amount must be above 0, with at most two decimals")
)

// A draft has no amount yet: it is never announced or shown to the customer.
// Setting the amount moves it to pending.
const (
	StatusDraft   = "draft"
	StatusPending = "pending"
)

// maxAmount is the largest value the DECIMAL(12,2) column holds.
const maxAmount = 9_999_999_999.99

// ValidateAmount rejects amounts that are not positive or not whole cents.
func ValidateAmount(a float64) error {
	if math.IsNaN(a) || math.IsInf(a, 0) || a <= 0 || a > maxAmount {
		return ErrInvalidAmount
	}
	s := strconv.FormatFloat(a, 'f', -1, 64)
	if i := strings.IndexByte(s, '.'); i >= 0 && len(s)-i-1 > 2 {
		return ErrInvalidAmount
	}
	return nil
}

func canSetAmount(status string) bool {
	return status == StatusDraft || status == StatusPending
}

type Invoice struct {
	ID         uuid.UUID `json:"id"`
	CustomerID *string   `json:"customer_id"`
	JobID      *string   `json:"job_id"`
	Amount     float64   `json:"amount"`
	Status     string    `json:"status"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
	// A suggested waiting charge for staff; never part of Amount, and never
	// sent to customers.
	DetentionMinutes        *int   `json:"detention_minutes,omitempty"`
	DetentionSuggestedCents *int64 `json:"detention_suggested_cents,omitempty"`
	// Payable: this caller may start a payment now. Payment is the newest
	// attempt. Both are filled by the handler, only with a payment provider.
	// OnHold: it cannot be edited or paid. Disputed is for staff, and also
	// shows a dispute on a paid invoice.
	OnHold   bool           `json:"on_hold"`
	Disputed bool           `json:"disputed,omitempty"`
	Payable  bool           `json:"payable"`
	Payment  *payments.Info `json:"payment,omitempty"`
}

type CreateInput struct {
	CustomerID *string `json:"customer_id"`
	JobID      *string `json:"job_id"`
	Amount     float64 `json:"amount"`
	Status     string  `json:"status"`
}

type ListFilter struct {
	CustomerID *string
	Status     *string
	HideDrafts bool
	Limit      int
	Cursor     cursor.Cursor
}

type Page struct {
	Invoices []Invoice
	Next     cursor.Cursor
}

type Repo struct {
	pool *pgxpool.Pool
}

func NewRepo(pool *pgxpool.Pool) *Repo {
	return &Repo{pool: pool}
}

// CreateTx inserts an invoice using the caller's transaction so the
// outbox envelope commits atomically with the data row.
func (r *Repo) CreateTx(ctx context.Context, tx pgx.Tx, inv Invoice) error {
	q := `INSERT INTO invoices (id, customer_id, job_id, amount, status, created_at, updated_at)
		  VALUES ($1, $2, $3, $4, $5, $6, $7)`
	_, err := tx.Exec(ctx, q, inv.ID, inv.CustomerID, inv.JobID, inv.Amount, inv.Status, inv.CreatedAt, inv.UpdatedAt)
	return err
}

// CreateFromJobTx inserts via UNIQUE(job_id) idempotency inside the
// caller's transaction. Returns true if a new row was inserted, false
// if a conflict skipped the insert (existing invoice — no new outbox
// envelope should be enqueued).
func (r *Repo) CreateFromJobTx(ctx context.Context, tx pgx.Tx, inv Invoice) (bool, error) {
	q := `INSERT INTO invoices (id, customer_id, job_id, amount, status, created_at, updated_at)
	      VALUES ($1, $2, $3, $4, $5, $6, $7)
	      ON CONFLICT (job_id) DO NOTHING`
	tag, err := tx.Exec(ctx, q, inv.ID, inv.CustomerID, inv.JobID, inv.Amount, inv.Status, inv.CreatedAt, inv.UpdatedAt)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}

func (r *Repo) List(ctx context.Context, f ListFilter) (Page, error) {
	limit := f.Limit
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	q := `SELECT id, customer_id, job_id, amount, status, created_at, updated_at, detention_minutes, detention_suggested_cents, ` + openDispute + `
		  FROM invoices
		  WHERE ($1::text IS NULL OR customer_id = $1::uuid)
		    AND (NOT $5::bool OR status <> 'draft')
		    AND ($6::text IS NULL OR status = $6)
		    AND ($2::timestamptz IS NULL
		         OR created_at < $2::timestamptz
		         OR (created_at = $2::timestamptz AND id < $3::uuid))
		  ORDER BY created_at DESC, id DESC
		  LIMIT $4`
	rows, err := r.pool.Query(ctx, q,
		f.CustomerID, nullableCursorTime(f.Cursor), nullableCursorID(f.Cursor), limit+1, f.HideDrafts, f.Status,
	)
	if err != nil {
		return Page{}, err
	}
	defer rows.Close()

	invoices := []Invoice{}
	for rows.Next() {
		var inv Invoice
		var disputed bool
		if err := rows.Scan(&inv.ID, &inv.CustomerID, &inv.JobID, &inv.Amount, &inv.Status, &inv.CreatedAt, &inv.UpdatedAt, &inv.DetentionMinutes, &inv.DetentionSuggestedCents, &disputed); err != nil {
			return Page{}, err
		}
		inv.applyDispute(disputed)
		invoices = append(invoices, inv)
	}
	if err := rows.Err(); err != nil {
		return Page{}, err
	}
	var next cursor.Cursor
	if len(invoices) > limit {
		last := invoices[limit-1]
		invoices = invoices[:limit]
		next = cursor.FromRow(last.CreatedAt, last.ID)
	}
	return Page{Invoices: invoices, Next: next}, nil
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

func (r *Repo) Get(ctx context.Context, id uuid.UUID) (Invoice, error) {
	q := `SELECT id, customer_id, job_id, amount, status, created_at, updated_at, detention_minutes, detention_suggested_cents, ` + openDispute + ` FROM invoices WHERE id = $1`
	var inv Invoice
	var disputed bool
	err := r.pool.QueryRow(ctx, q, id).Scan(&inv.ID, &inv.CustomerID, &inv.JobID, &inv.Amount, &inv.Status, &inv.CreatedAt, &inv.UpdatedAt, &inv.DetentionMinutes, &inv.DetentionSuggestedCents, &disputed)
	inv.applyDispute(disputed)
	if errors.Is(err, pgx.ErrNoRows) {
		return inv, ErrNotFound
	}
	return inv, err
}

// GetForUpdateTx reads a row and locks it until tx ends.
func (r *Repo) GetForUpdateTx(ctx context.Context, tx pgx.Tx, id uuid.UUID) (Invoice, error) {
	q := `SELECT id, customer_id, job_id, amount, status, created_at, updated_at, detention_minutes, detention_suggested_cents FROM invoices WHERE id = $1 FOR UPDATE`
	var inv Invoice
	err := tx.QueryRow(ctx, q, id).Scan(&inv.ID, &inv.CustomerID, &inv.JobID, &inv.Amount, &inv.Status, &inv.CreatedAt, &inv.UpdatedAt, &inv.DetentionMinutes, &inv.DetentionSuggestedCents)
	if errors.Is(err, pgx.ErrNoRows) {
		return inv, ErrNotFound
	}
	if err != nil {
		return inv, err
	}
	return inv, r.disputedTx(ctx, tx, &inv)
}

func (r *Repo) UpdateAmountTx(ctx context.Context, tx pgx.Tx, id uuid.UUID, amount float64, status string) (Invoice, error) {
	q := `UPDATE invoices SET amount = $2, status = $3, updated_at = now() WHERE id = $1
	      RETURNING id, customer_id, job_id, amount, status, created_at, updated_at, detention_minutes, detention_suggested_cents`
	var inv Invoice
	err := tx.QueryRow(ctx, q, id, amount, status).Scan(&inv.ID, &inv.CustomerID, &inv.JobID, &inv.Amount, &inv.Status, &inv.CreatedAt, &inv.UpdatedAt, &inv.DetentionMinutes, &inv.DetentionSuggestedCents)
	return inv, err
}

// SetStatusTx moves an invoice along its payment.
func (r *Repo) SetStatusTx(ctx context.Context, tx pgx.Tx, id uuid.UUID, status string) error {
	_, err := tx.Exec(ctx, `UPDATE invoices SET status = $2, updated_at = now() WHERE id = $1`, id, status)
	return err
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

func (s *Service) Get(ctx context.Context, id uuid.UUID) (Invoice, error) {
	return s.repo.Get(ctx, id)
}

func (s *Service) Create(ctx context.Context, in CreateInput) (Invoice, error) {
	customerID, err := uuid.Parse(*in.CustomerID)
	if err != nil {
		return Invoice{}, fmt.Errorf("invalid customer_id: %w", err)
	}
	inv := Invoice{
		ID:         uuid.New(),
		CustomerID: in.CustomerID,
		JobID:      in.JobID,
		Amount:     in.Amount,
		Status:     "pending",
		CreatedAt:  time.Now().UTC(),
		UpdatedAt:  time.Now().UTC(),
	}
	err = s.withTx(ctx, func(tx pgx.Tx) error {
		if err := s.repo.CreateTx(ctx, tx, inv); err != nil {
			return fmt.Errorf("create invoice: %w", err)
		}
		// A dispute may be waiting for this job.
		if err := s.repo.disputedTx(ctx, tx, &inv); err != nil {
			return err
		}
		if err := s.audit.WriteTx(ctx, tx, audit.Entry{
			Action: "invoice.create", Resource: "invoice",
			ResourceID: inv.ID, After: inv,
		}); err != nil {
			return err
		}
		return s.pub.PublishWithTx(ctx, tx, events.SubjectInvoiceCreated, events.InvoiceCreated{
			InvoiceID:  inv.ID.String(),
			CustomerID: customerID.String(),
			Amount:     inv.Amount,
		})
	})
	if err != nil {
		return Invoice{}, err
	}
	return inv, nil
}

// CreateFromJob auto-drafts an invoice when a job completes. The draft has no
// amount, so no invoices.created event is published until SetAmount. Idempotent
// via UNIQUE(job_id).
func (s *Service) CreateFromJob(ctx context.Context, jobID, customerID string) (Invoice, error) {
	cidStr := customerID
	jobIDStr := jobID
	inv := Invoice{
		ID:         uuid.New(),
		CustomerID: &cidStr,
		JobID:      &jobIDStr,
		Amount:     0,
		Status:     StatusDraft,
		CreatedAt:  time.Now().UTC(),
		UpdatedAt:  time.Now().UTC(),
	}
	err := s.withTx(ctx, func(tx pgx.Tx) error {
		if _, err := s.repo.CreateFromJobTx(ctx, tx, inv); err != nil {
			return fmt.Errorf("create invoice from job: %w", err)
		}
		return nil
	})
	if err != nil {
		return Invoice{}, err
	}
	return inv, nil
}

// SuggestDetention records the waiting charge suggested for a job's invoice,
// however the invoice came to be. The amount is not touched.
func (s *Service) SuggestDetention(ctx context.Context, jobID string, minutes int, cents int64) error {
	var m *int
	var c *int64
	if minutes > 0 {
		m = &minutes
	}
	if cents > 0 {
		c = &cents
	}
	if m == nil && c == nil {
		return nil
	}
	_, err := s.pool.Exec(ctx,
		`UPDATE invoices SET detention_minutes = $2, detention_suggested_cents = $3 WHERE job_id = $1`, jobID, m, c)
	if err != nil {
		return fmt.Errorf("store suggestion: %w", err)
	}
	return nil
}

// SetAmount sets or corrects the amount. A draft moves to pending and is
// announced with invoices.created, in the same transaction; correcting a
// pending invoice does not announce it again. The row lock makes concurrent
// calls see the status one after the other.
func (s *Service) SetAmount(ctx context.Context, id uuid.UUID, amount float64) (Invoice, error) {
	if err := ValidateAmount(amount); err != nil {
		return Invoice{}, err
	}
	var updated Invoice
	err := s.withTx(ctx, func(tx pgx.Tx) error {
		before, err := s.repo.GetForUpdateTx(ctx, tx, id)
		if err != nil {
			return err
		}
		if !canSetAmount(before.Status) {
			return ErrInvalidStatus
		}
		if before.OnHold {
			return ErrOnHold
		}
		updated, err = s.repo.UpdateAmountTx(ctx, tx, id, amount, StatusPending)
		if err != nil {
			return err
		}
		updated.applyDispute(before.Disputed)
		if err := s.audit.WriteTx(ctx, tx, audit.Entry{
			Action: "invoice.set_amount", Resource: "invoice",
			ResourceID: id, Before: before, After: updated,
		}); err != nil {
			return err
		}
		if before.Status != StatusDraft {
			return nil
		}
		customerID := ""
		if updated.CustomerID != nil {
			customerID = *updated.CustomerID
		}
		return s.pub.PublishWithTx(ctx, tx, events.SubjectInvoiceCreated, events.InvoiceCreated{
			InvoiceID:  updated.ID.String(),
			CustomerID: customerID,
			Amount:     updated.Amount,
		})
	})
	if err != nil {
		return Invoice{}, err
	}
	return updated, nil
}
