package payout

// Settlement statements (FEAT-32): what a driver was paid in a period, with
// adjustments staff record by hand. Adjustments never reach the bank.

import (
	"context"
	"fmt"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/tobiasworkstech/truck_work/pkg/audit"
	"github.com/tobiasworkstech/truck_work/pkg/payments"
)

const (
	dateLayout         = "2006-01-02"
	maxSettlementDays  = 92
	maxAdjustmentCents = 100_000_000
	maxReason          = 500
)

type SettlementLine struct {
	PayoutID      uuid.UUID  `json:"payout_id"`
	JobID         *uuid.UUID `json:"job_id"`
	PaidAt        time.Time  `json:"paid_at"`
	AmountCents   int64      `json:"amount_cents"`
	ExpensesCents int64      `json:"expenses_cents"`
}

type Adjustment struct {
	ID          uuid.UUID `json:"id"`
	DriverID    uuid.UUID `json:"driver_id,omitzero"`
	AmountCents int64     `json:"amount_cents"`
	Reason      string    `json:"reason"`
	Date        string    `json:"date"`
}

type SettlementTotals struct {
	AmountCents      int64 `json:"amount_cents"`
	ExpensesCents    int64 `json:"expenses_cents"`
	AdjustmentsCents int64 `json:"adjustments_cents"`
	TotalCents       int64 `json:"total_cents"`
}

type Settlement struct {
	DriverID    uuid.UUID        `json:"driver_id"`
	From        string           `json:"from"`
	To          string           `json:"to"`
	Lines       []SettlementLine `json:"lines"`
	Adjustments []Adjustment     `json:"adjustments"`
	Totals      SettlementTotals `json:"totals"`
}

// period is the statement's dates, both inclusive, and the instants they
// cover in the settlement time zone.
type period struct {
	From, To   string
	Start, End time.Time
}

// parsePeriod reads from and to; msg says what is wrong with them.
func parsePeriod(from, to string, zone *time.Location) (p period, msg string) {
	f, err1 := time.ParseInLocation(dateLayout, from, zone)
	t, err2 := time.ParseInLocation(dateLayout, to, zone)
	if err1 != nil || err2 != nil {
		return p, "from and to must be dates, YYYY-MM-DD"
	}
	if t.Before(f) {
		return p, "to is before from"
	}
	// Calendar days, whatever the clocks did in between.
	if t.After(f.AddDate(0, 0, maxSettlementDays-1)) {
		return p, "at most 92 days"
	}
	return period{From: from, To: to, Start: f, End: t.AddDate(0, 0, 1)}, ""
}

func (t *SettlementTotals) add(s Settlement) {
	for _, l := range s.Lines {
		t.AmountCents += l.AmountCents
		t.ExpensesCents += l.ExpensesCents
	}
	for _, a := range s.Adjustments {
		t.AdjustmentsCents += a.AmountCents
	}
	t.TotalCents = t.AmountCents + t.ExpensesCents + t.AdjustmentsCents
}

// Settlement reads one consistent picture of a driver's period. Only paid
// payouts appear: a returned one drops out.
func (s *Service) Settlement(ctx context.Context, driverID uuid.UUID, p period) (Settlement, error) {
	out := Settlement{DriverID: driverID, From: p.From, To: p.To,
		Lines: []SettlementLine{}, Adjustments: []Adjustment{}}
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return out, fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	rows, err := tx.Query(ctx, `
		SELECT p.id, p.job_id, p.paid_at, p.amount::float8,
		       COALESCE((SELECT sum(e.amount_cents) FROM expenses e WHERE e.payout_id = p.id), 0)::bigint
		FROM payouts p
		WHERE p.driver_id = $1 AND p.status = 'paid' AND p.paid_at >= $2 AND p.paid_at < $3
		ORDER BY p.paid_at, p.id`, driverID, p.Start, p.End)
	if err != nil {
		return out, fmt.Errorf("settlement payouts: %w", err)
	}
	for rows.Next() {
		var l SettlementLine
		var amount float64
		if err := rows.Scan(&l.PayoutID, &l.JobID, &l.PaidAt, &amount, &l.ExpensesCents); err != nil {
			rows.Close()
			return out, fmt.Errorf("settlement line: %w", err)
		}
		l.AmountCents = payments.Cents(amount)
		out.Lines = append(out.Lines, l)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return out, fmt.Errorf("settlement payouts: %w", err)
	}

	rows, err = tx.Query(ctx, `SELECT id, amount_cents, reason, to_char(entry_date, 'YYYY-MM-DD')
		FROM settlement_adjustments WHERE driver_id = $1 AND entry_date BETWEEN $2::date AND $3::date
		ORDER BY entry_date, created_at, id`, driverID, p.From, p.To)
	if err != nil {
		return out, fmt.Errorf("settlement adjustments: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var a Adjustment
		if err := rows.Scan(&a.ID, &a.AmountCents, &a.Reason, &a.Date); err != nil {
			return out, fmt.Errorf("adjustment: %w", err)
		}
		out.Adjustments = append(out.Adjustments, a)
	}
	if err := rows.Err(); err != nil {
		return out, fmt.Errorf("settlement adjustments: %w", err)
	}
	out.Totals.add(out)
	return out, nil
}

func invalidAdjustment(cents int64, reason, date string) string {
	if cents == 0 || cents > maxAdjustmentCents || cents < -maxAdjustmentCents {
		return "amount_cents must not be 0 and at most 100000000 either way"
	}
	if n := utf8.RuneCountInString(reason); n < 1 || n > maxReason {
		return "reason required, at most 500 characters"
	}
	if _, err := time.Parse(dateLayout, date); err != nil {
		return "date must be YYYY-MM-DD"
	}
	return ""
}

// AddAdjustment records an adjustment for statements.
func (s *Service) AddAdjustment(ctx context.Context, a Adjustment, by string) (Adjustment, error) {
	a.ID = uuid.New()
	err := s.withTx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO settlement_adjustments (id, driver_id, amount_cents, reason, entry_date, created_by)
			VALUES ($1, $2, $3, $4, $5::date, $6)`, a.ID, a.DriverID, a.AmountCents, a.Reason, a.Date, by); err != nil {
			return fmt.Errorf("insert adjustment: %w", err)
		}
		return s.audit.WriteTx(ctx, tx, audit.Entry{
			Action: "settlement.adjust", Resource: "settlement_adjustment", ResourceID: a.ID,
			After: map[string]any{"driver_id": a.DriverID, "amount_cents": a.AmountCents, "date": a.Date},
		})
	})
	if err != nil {
		return Adjustment{}, err
	}
	return a, nil
}
