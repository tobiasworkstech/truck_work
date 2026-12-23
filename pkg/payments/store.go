package payments

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// The table names come from Options, set in code, never from input.

type payment struct {
	ID          uuid.UUID
	SubjectID   uuid.UUID
	TransferID  string
	AmountCents int64
	State       string
	PrevStatus  string
	PartyID     string
}

// Key is the attempt's idempotency key: a retry reuses it, a new attempt has a
// new id and so a new key.
func (p payment) Key(kind string) string { return kind + "-" + p.ID.String() }

// Info is a payment attempt as the API shows it.
type Info struct {
	State       string    `json:"state"`
	FailureCode string    `json:"failure_code,omitempty"`
	Simulated   bool      `json:"simulated"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// Attempt is an Info with the details only staff see.
type Attempt struct {
	ID uuid.UUID `json:"id"`
	Info
	AmountCents int64  `json:"amount_cents"`
	TransferID  string `json:"provider_transfer_id,omitempty"`
}

const paymentCols = `id, subject_id, COALESCE(provider_transfer_id, ''), amount_cents, state, prev_status, party_id`

func scanPayment(row pgx.Row, p *payment) error {
	return row.Scan(&p.ID, &p.SubjectID, &p.TransferID, &p.AmountCents, &p.State, &p.PrevStatus, &p.PartyID)
}

func (e *Engine) insert(ctx context.Context, tx pgx.Tx, p payment, clientKey string) error {
	// The first check waits one interval, so the poller does not race the
	// request that is about to send it.
	_, err := tx.Exec(ctx, `INSERT INTO `+e.opt.Table+`
		(id, subject_id, amount_cents, state, prev_status, party_id, idempotency_key, client_key,
		 created_at, updated_at, next_check_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, NULLIF($8, ''),
		 clock_timestamp(), clock_timestamp(), clock_timestamp() + $9 * INTERVAL '1 millisecond')`,
		p.ID, p.SubjectID, p.AmountCents, p.State, p.PrevStatus, p.PartyID, p.Key(e.opt.Kind), clientKey,
		e.opt.PollInterval.Milliseconds())
	if err != nil {
		return fmt.Errorf("insert payment: %w", err)
	}
	return nil
}

func (e *Engine) oneID(ctx context.Context, tx pgx.Tx, where string, args ...any) (uuid.UUID, error) {
	var id uuid.UUID
	err := tx.QueryRow(ctx, `SELECT id FROM `+e.opt.Table+` WHERE `+where, args...).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, nil
	}
	return id, err
}

func (e *Engine) findByClientKey(ctx context.Context, tx pgx.Tx, subjectID uuid.UUID, key string) (uuid.UUID, error) {
	return e.oneID(ctx, tx, `subject_id = $1 AND client_key = $2`, subjectID, key)
}

func (e *Engine) findActive(ctx context.Context, tx pgx.Tx, subjectID uuid.UUID) (uuid.UUID, error) {
	return e.oneID(ctx, tx, `subject_id = $1 AND state = 'processing'`, subjectID)
}

func (e *Engine) byID(ctx context.Context, id uuid.UUID) (payment, error) {
	var p payment
	err := scanPayment(e.pool.QueryRow(ctx, `SELECT `+paymentCols+` FROM `+e.opt.Table+` WHERE id = $1`, id), &p)
	if err != nil {
		return p, fmt.Errorf("get payment: %w", err)
	}
	return p, nil
}

func (e *Engine) lockPayment(ctx context.Context, tx pgx.Tx, id, subjectID uuid.UUID) (payment, error) {
	var p payment
	err := scanPayment(tx.QueryRow(ctx,
		`SELECT `+paymentCols+` FROM `+e.opt.Table+` WHERE id = $1 AND subject_id = $2 FOR UPDATE`, id, subjectID), &p)
	return p, err
}

func (e *Engine) hasPayment(ctx context.Context, tx pgx.Tx, subjectID uuid.UUID) (bool, error) {
	var found bool
	err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM `+e.opt.Table+` WHERE subject_id = $1)`, subjectID).Scan(&found)
	return found, err
}

func (e *Engine) setState(ctx context.Context, tx pgx.Tx, id uuid.UUID, state, code string) error {
	_, err := tx.Exec(ctx, `UPDATE `+e.opt.Table+`
		SET state = $2, failure_code = NULLIF($3, ''), updated_at = clock_timestamp() WHERE id = $1`, id, state, code)
	if err != nil {
		return fmt.Errorf("update payment: %w", err)
	}
	return nil
}

func (e *Engine) setTransferID(ctx context.Context, tx pgx.Tx, id uuid.UUID, transferID string) error {
	_, err := tx.Exec(ctx, `UPDATE `+e.opt.Table+` SET provider_transfer_id = $2 WHERE id = $1`, id, transferID)
	if err != nil {
		return fmt.Errorf("store transfer id: %w", err)
	}
	return nil
}

func (e *Engine) recordEvent(ctx context.Context, tx pgx.Tx, eventID string) (bool, error) {
	tag, err := tx.Exec(ctx, `INSERT INTO `+e.opt.EventsTable+` (event_id) VALUES ($1) ON CONFLICT DO NOTHING`, eventID)
	if err != nil {
		return false, fmt.Errorf("record webhook event: %w", err)
	}
	return tag.RowsAffected() > 0, nil
}

// claimDue takes the attempts to check and schedules their next check, so
// replicas do not work on the same ones. Settled attempts are checked ten times
// less often, for a late return whose webhook was lost.
func (e *Engine) claimDue(ctx context.Context) ([]payment, error) {
	rows, err := e.pool.Query(ctx, `
		UPDATE `+e.opt.Table+` p SET next_check_at = clock_timestamp()
		     + $1 * (CASE WHEN p.state = 'settled' THEN 10 ELSE 1 END) * INTERVAL '1 millisecond'
		WHERE p.id IN (
			SELECT id FROM `+e.opt.Table+`
			WHERE next_check_at <= clock_timestamp()
			  AND (state = 'processing' OR (state = 'settled' AND created_at > clock_timestamp() - $2 * INTERVAL '1 second'))
			ORDER BY next_check_at LIMIT 50 FOR UPDATE SKIP LOCKED)
		RETURNING `+paymentCols,
		e.opt.PollInterval.Milliseconds(), int64(returnWindow.Seconds()))
	if err != nil {
		return nil, fmt.Errorf("claim payments: %w", err)
	}
	defer rows.Close()
	var out []payment
	for rows.Next() {
		var p payment
		if err := scanPayment(rows, &p); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

const attemptCols = `subject_id, id, state, COALESCE(failure_code, ''), amount_cents,
	COALESCE(provider_transfer_id, ''), created_at, updated_at`

func (e *Engine) attempts(ctx context.Context, query string, args ...any) (ids []uuid.UUID, out []Attempt, err error) {
	rows, err := e.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, nil, fmt.Errorf("list payments: %w", err)
	}
	defer rows.Close()
	out = []Attempt{}
	for rows.Next() {
		var subject uuid.UUID
		a := Attempt{Info: Info{Simulated: true}}
		if err := rows.Scan(&subject, &a.ID, &a.State, &a.FailureCode, &a.AmountCents,
			&a.TransferID, &a.CreatedAt, &a.UpdatedAt); err != nil {
			return nil, nil, err
		}
		ids, out = append(ids, subject), append(out, a)
	}
	return ids, out, rows.Err()
}

// Latest returns the newest attempt of each record that has one.
func (e *Engine) Latest(ctx context.Context, subjectIDs []uuid.UUID) (map[uuid.UUID]Info, error) {
	ids, list, err := e.attempts(ctx, `SELECT DISTINCT ON (subject_id) `+attemptCols+` FROM `+e.opt.Table+`
		WHERE subject_id = ANY($1) ORDER BY subject_id, created_at DESC, id DESC`, subjectIDs)
	if err != nil {
		return nil, err
	}
	out := make(map[uuid.UUID]Info, len(ids))
	for i, id := range ids {
		out[id] = list[i].Info
	}
	return out, nil
}

// Attempts returns every attempt of a record, newest first.
func (e *Engine) Attempts(ctx context.Context, subjectID uuid.UUID) ([]Attempt, error) {
	_, list, err := e.attempts(ctx, `SELECT `+attemptCols+` FROM `+e.opt.Table+`
		WHERE subject_id = $1 ORDER BY created_at DESC, id DESC`, subjectID)
	return list, err
}
