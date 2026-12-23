package payout

// Trip expenses (FEAT-31). Notes and receipts stay here: they are not logged,
// audited or published.

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/tobiasworkstech/truck_work/pkg/audit"
	"github.com/tobiasworkstech/truck_work/pkg/cursor"
)

const (
	ExpenseSubmitted = "submitted"
	ExpenseApproved  = "approved"
	ExpenseRejected  = "rejected"

	maxExpenseCents = 1_000_000
	maxExpenseNote  = 500
)

var (
	ErrExpenseNotFound = errors.New("expense not found")
	ErrDecided         = errors.New("the expense has already been decided")
	ErrPayoutSent      = errors.New("payout already sent")
)

var expenseKinds = []string{"fuel", "toll", "scale", "other"}

func invalidExpense(kind string, cents int64, note string) string {
	switch {
	case !slices.Contains(expenseKinds, kind):
		return "kind must be fuel, toll, scale or other"
	case cents < 1 || cents > maxExpenseCents:
		return "amount_cents must be 1 to 1000000"
	case utf8.RuneCountInString(note) > maxExpenseNote:
		return "note must be at most 500 characters"
	}
	return ""
}

type Expense struct {
	ID           uuid.UUID  `json:"id"`
	JobID        uuid.UUID  `json:"job_id"`
	DriverID     uuid.UUID  `json:"driver_id"`
	Kind         string     `json:"kind"`
	AmountCents  int64      `json:"amount_cents"`
	Note         string     `json:"note"`
	HasReceipt   bool       `json:"has_receipt"`
	Status       string     `json:"status"`
	CreatedAt    time.Time  `json:"created_at"`
	DecidedAt    *time.Time `json:"decided_at,omitempty"`
	DecisionNote string     `json:"decision_note"`
	PayoutID     *uuid.UUID `json:"payout_id,omitempty"`
	ReceiptKey   string     `json:"-"`
}

type NewExpense struct {
	ID          uuid.UUID
	JobID       uuid.UUID
	DriverID    uuid.UUID
	Kind, Note  string
	AmountCents int64
	ReceiptKey  string
	Key         uuid.UUID // Idempotency-Key, Nil if none
}

type ExpenseFilter struct {
	DriverID, JobID *uuid.UUID
	Status          string
	Limit           int
	Cursor          cursor.Cursor
}

const expenseCols = `id, job_id, driver_id, kind, amount_cents, note, receipt_key IS NOT NULL, status,
	created_at, decided_at, decision_note, payout_id, COALESCE(receipt_key, '')`

func scanExpense(row pgx.Row) (Expense, error) {
	var e Expense
	err := row.Scan(&e.ID, &e.JobID, &e.DriverID, &e.Kind, &e.AmountCents, &e.Note, &e.HasReceipt, &e.Status,
		&e.CreatedAt, &e.DecidedAt, &e.DecisionNote, &e.PayoutID, &e.ReceiptKey)
	if errors.Is(err, pgx.ErrNoRows) {
		return Expense{}, ErrExpenseNotFound
	}
	return e, err
}

func (s *Service) Expense(ctx context.Context, id uuid.UUID) (Expense, error) {
	return scanExpense(s.pool.QueryRow(ctx, `SELECT `+expenseCols+` FROM expenses WHERE id = $1`, id))
}

// ExpenseByKey returns what a driver already sent under this key.
func (s *Service) ExpenseByKey(ctx context.Context, driverID, key uuid.UUID) (Expense, error) {
	return scanExpense(s.pool.QueryRow(ctx,
		`SELECT `+expenseCols+` FROM expenses WHERE driver_id = $1 AND idempotency_key = $2`, driverID, key))
}

// HasJob reports whether the driver has the job now.
func (s *Service) HasJob(ctx context.Context, jobID, driverID uuid.UUID) (bool, error) {
	holder, released, err := jobDriver(ctx, s.pool, jobID)
	if errors.Is(err, ErrJobUnknown) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return !released && holder == driverID, nil
}

// SubmitExpense stores an expense. created is false for a repeated key, and
// the caller then drops the receipt it uploaded.
func (s *Service) SubmitExpense(ctx context.Context, in NewExpense) (Expense, bool, error) {
	var key *uuid.UUID
	if in.Key != uuid.Nil {
		key = &in.Key
	}
	e, err := scanExpense(s.pool.QueryRow(ctx, `
		INSERT INTO expenses (id, driver_id, job_id, kind, amount_cents, note, receipt_key, idempotency_key)
		VALUES ($1, $2, $3, $4, $5, $6, NULLIF($7, ''), $8)
		ON CONFLICT (driver_id, idempotency_key) DO NOTHING
		RETURNING `+expenseCols,
		in.ID, in.DriverID, in.JobID, in.Kind, in.AmountCents, in.Note, in.ReceiptKey, key))
	if errors.Is(err, ErrExpenseNotFound) {
		e, err = s.ExpenseByKey(ctx, in.DriverID, in.Key)
		return e, false, err
	}
	if err != nil {
		return Expense{}, false, fmt.Errorf("insert expense: %w", err)
	}
	return e, true, nil
}

func (s *Service) Expenses(ctx context.Context, f ExpenseFilter) ([]Expense, cursor.Cursor, error) {
	limit := f.Limit
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := s.pool.Query(ctx, `SELECT `+expenseCols+` FROM expenses
		WHERE ($1::uuid IS NULL OR driver_id = $1) AND ($2::uuid IS NULL OR job_id = $2)
		  AND ($3 = '' OR status = $3)
		  AND ($4::timestamptz IS NULL OR created_at < $4::timestamptz
		       OR (created_at = $4::timestamptz AND id < $5::uuid))
		ORDER BY created_at DESC, id DESC LIMIT $6`,
		f.DriverID, f.JobID, f.Status, nullableCursorTime(f.Cursor), nullableCursorID(f.Cursor), limit+1)
	if err != nil {
		return nil, cursor.Cursor{}, fmt.Errorf("list expenses: %w", err)
	}
	defer rows.Close()
	out := []Expense{}
	for rows.Next() {
		e, err := scanExpense(rows)
		if err != nil {
			return nil, cursor.Cursor{}, fmt.Errorf("scan expense: %w", err)
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, cursor.Cursor{}, err
	}
	var next cursor.Cursor
	if len(out) > limit {
		last := out[limit-1]
		out = out[:limit]
		next = cursor.FromRow(last.CreatedAt, last.ID)
	}
	return out, next, nil
}

func decideTx(ctx context.Context, tx pgx.Tx, id uuid.UUID, status, note, by string) error {
	_, err := tx.Exec(ctx, `UPDATE expenses SET status = $2, decision_note = $3, decided_by = $4, decided_at = now()
		WHERE id = $1`, id, status, note, by)
	if err != nil {
		return fmt.Errorf("decide expense: %w", err)
	}
	return nil
}

func (s *Service) auditExpense(ctx context.Context, tx pgx.Tx, action string, e Expense) error {
	return s.audit.WriteTx(ctx, tx, audit.Entry{
		Action: "expense." + action, Resource: "expense", ResourceID: e.ID,
		After: map[string]any{"job_id": e.JobID, "driver_id": e.DriverID, "amount_cents": e.AmountCents},
	})
}

// ApproveExpense approves an expense and puts it on the payout that will pay
// it. It is refused while, or after, the driver's payout for the job is sent.
func (s *Service) ApproveExpense(ctx context.Context, id uuid.UUID, note, by string) (Expense, error) {
	e, err := s.Expense(ctx, id)
	if err != nil {
		return Expense{}, err
	}
	err = s.withTx(ctx, func(tx pgx.Tx) error {
		if err := lockJob(ctx, tx, e.JobID); err != nil {
			return err
		}
		// Payout rows before anything else: a payment starting now either
		// sees this expense or makes this approval fail.
		payouts, err := lockJobPayouts(ctx, tx, e.JobID)
		if err != nil {
			return err
		}
		cur, err := scanExpense(tx.QueryRow(ctx, `SELECT `+expenseCols+` FROM expenses WHERE id = $1 FOR UPDATE`, id))
		if err != nil {
			return err
		}
		switch cur.Status {
		case ExpenseApproved:
			return nil
		case ExpenseRejected:
			return ErrDecided
		}
		st, err := readJobState(ctx, tx, cur.JobID, cur.DriverID)
		if err != nil {
			return err
		}
		if decide(st, driverJobPayout(payouts, cur.DriverID), hasJobPayout(payouts)) == placeSent {
			return ErrPayoutSent
		}
		if err := decideTx(ctx, tx, id, ExpenseApproved, note, by); err != nil {
			return err
		}
		if err := s.auditExpense(ctx, tx, "approve", cur); err != nil {
			return err
		}
		return settleExpenses(ctx, tx, cur.JobID)
	})
	if err != nil {
		return Expense{}, err
	}
	return s.Expense(ctx, id)
}

func (s *Service) RejectExpense(ctx context.Context, id uuid.UUID, note, by string) (Expense, error) {
	err := s.withTx(ctx, func(tx pgx.Tx) error {
		cur, err := scanExpense(tx.QueryRow(ctx, `SELECT `+expenseCols+` FROM expenses WHERE id = $1 FOR UPDATE`, id))
		if err != nil {
			return err
		}
		switch cur.Status {
		case ExpenseRejected:
			return nil
		case ExpenseApproved:
			return ErrDecided
		}
		if err := decideTx(ctx, tx, id, ExpenseRejected, note, by); err != nil {
			return err
		}
		return s.auditExpense(ctx, tx, "reject", cur)
	})
	if err != nil {
		return Expense{}, err
	}
	return s.Expense(ctx, id)
}
