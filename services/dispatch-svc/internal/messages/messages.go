// Package messages owns the notes dispatchers and drivers exchange on a job.
// The text is stored here and nowhere else: never logged, put in an event, an
// audit entry or an SMS.
package messages

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/tobiasworkstech/truck_work/pkg/cursor"
)

const (
	SenderStaff  = "staff"
	SenderDriver = "driver"
	maxText      = 1000
	// dispatchName is what a driver reads in place of a staff member's name.
	dispatchName = "Dispatch"
)

var ErrNotFound = errors.New("job not found")

// clean trims the text; ok is false unless 1..1000 characters remain.
func clean(text string) (string, bool) {
	text = strings.TrimSpace(text)
	n := utf8.RuneCountInString(text)
	// Postgres cannot store a NUL.
	return text, n >= 1 && n <= maxText && !strings.ContainsRune(text, 0) && utf8.ValidString(text)
}

type Message struct {
	ID         uuid.UUID `json:"id"`
	JobID      uuid.UUID `json:"job_id"`
	Sender     string    `json:"sender"`
	SenderName string    `json:"sender_name"`
	Text       string    `json:"text"`
	CreatedAt  time.Time `json:"created_at"`
}

// Viewer is who is reading or writing. DriverID is nil for staff, who see
// everything.
type Viewer struct {
	Sub      string
	Name     string
	DriverID *uuid.UUID
}

type Page struct {
	Messages   []Message
	LastReadAt *time.Time
	Next       cursor.Cursor
}

type Repo struct{ pool *pgxpool.Pool }

func NewRepo(pool *pgxpool.Pool) *Repo { return &Repo{pool: pool} }

const columns = `id, job_id, sender, sender_name, body, created_at`

func scan(row pgx.Row) (Message, error) {
	var m Message
	err := row.Scan(&m.ID, &m.JobID, &m.Sender, &m.SenderName, &m.Text, &m.CreatedAt)
	return m, err
}

// access locks the job against reassignment and returns since when the viewer
// may see messages (nil: all of them). A driver who does not have the job gets
// ErrNotFound.
func access(ctx context.Context, tx pgx.Tx, jobID uuid.UUID, v Viewer) (*time.Time, error) {
	var driver *uuid.UUID
	var since *time.Time
	err := tx.QueryRow(ctx, `SELECT driver_id, driver_since FROM jobs WHERE id = $1 FOR SHARE`, jobID).Scan(&driver, &since)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("job access: %w", err)
	}
	if v.DriverID == nil {
		return nil, nil
	}
	if driver == nil || *driver != *v.DriverID {
		return nil, ErrNotFound
	}
	return since, nil
}

func (r *Repo) inTx(ctx context.Context, fn func(tx pgx.Tx) error) error {
	tx, err := r.pool.Begin(ctx)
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

// Send stores a message. created is false for a repeat of an earlier key.
func (r *Repo) Send(ctx context.Context, jobID uuid.UUID, v Viewer, text string, key uuid.UUID) (Message, bool, error) {
	sender, name := SenderStaff, v.Name
	var idem *uuid.UUID
	if key != uuid.Nil {
		idem = &key
	}
	var m Message
	created := true
	err := r.inTx(ctx, func(tx pgx.Tx) error {
		if _, err := access(ctx, tx, jobID, v); err != nil {
			return err
		}
		if v.DriverID != nil {
			sender = SenderDriver
			if err := tx.QueryRow(ctx, `SELECT name FROM drivers WHERE id = $1`, *v.DriverID).Scan(&name); err != nil &&
				!errors.Is(err, pgx.ErrNoRows) {
				return fmt.Errorf("driver name: %w", err)
			}
		}
		if name == "" {
			name = dispatchName
		}
		var err error
		m, err = scan(tx.QueryRow(ctx, `
			INSERT INTO job_messages (id, job_id, sender, sender_sub, sender_name, body, idempotency_key)
			VALUES ($1, $2, $3, $4, $5, $6, $7)
			ON CONFLICT (job_id, sender_sub, idempotency_key) DO NOTHING
			RETURNING `+columns, uuid.New(), jobID, sender, v.Sub, name, text, idem))
		if errors.Is(err, pgx.ErrNoRows) {
			created = false
			m, err = scan(tx.QueryRow(ctx, `SELECT `+columns+` FROM job_messages
				WHERE job_id = $1 AND sender_sub = $2 AND idempotency_key = $3`, jobID, v.Sub, idem))
		}
		if err != nil {
			return fmt.Errorf("store message: %w", err)
		}
		return nil
	})
	if err != nil {
		return Message{}, false, err
	}
	return m, created, nil
}

// List pages the messages the viewer may see, newest first.
func (r *Repo) List(ctx context.Context, jobID uuid.UUID, v Viewer, limit int, cur cursor.Cursor) (Page, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	var at, id any
	if !cur.Empty() {
		at, id = cur.Time, cur.ID
	}
	page := Page{Messages: []Message{}}
	err := r.inTx(ctx, func(tx pgx.Tx) error {
		since, err := access(ctx, tx, jobID, v)
		if err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT `+columns+` FROM job_messages
			WHERE job_id = $1 AND ($2::timestamptz IS NULL OR created_at >= $2)
			  AND ($3::timestamptz IS NULL OR created_at < $3::timestamptz
			       OR (created_at = $3::timestamptz AND id < $4::uuid))
			ORDER BY created_at DESC, id DESC LIMIT $5`, jobID, since, at, id, limit+1)
		if err != nil {
			return fmt.Errorf("list messages: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			m, err := scan(rows)
			if err != nil {
				return fmt.Errorf("scan message: %w", err)
			}
			if v.DriverID != nil && m.Sender == SenderStaff {
				m.SenderName = dispatchName
			}
			page.Messages = append(page.Messages, m)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		rows.Close()
		err = tx.QueryRow(ctx, `SELECT last_read_at FROM job_message_reads WHERE job_id = $1 AND reader = $2`,
			jobID, v.Sub).Scan(&page.LastReadAt)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("last read: %w", err)
		}
		return nil
	})
	if err != nil {
		return Page{}, err
	}
	if len(page.Messages) > limit {
		last := page.Messages[limit-1]
		page.Messages = page.Messages[:limit]
		page.Next = cursor.FromRow(last.CreatedAt, last.ID)
	}
	return page, nil
}

// MarkRead records that the viewer has seen the job's messages up to now.
func (r *Repo) MarkRead(ctx context.Context, jobID uuid.UUID, v Viewer) (time.Time, error) {
	var at time.Time
	err := r.inTx(ctx, func(tx pgx.Tx) error {
		if _, err := access(ctx, tx, jobID, v); err != nil {
			return err
		}
		return tx.QueryRow(ctx, `
			INSERT INTO job_message_reads (job_id, reader, last_read_at) VALUES ($1, $2, clock_timestamp())
			ON CONFLICT (job_id, reader) DO UPDATE SET last_read_at = EXCLUDED.last_read_at
			RETURNING last_read_at`, jobID, v.Sub).Scan(&at)
	})
	return at, err
}

const purgeBatch = 1000

// Purge deletes messages older than cutoff, a batch at a time.
func (r *Repo) Purge(ctx context.Context, cutoff time.Time) (int64, error) {
	var total int64
	for {
		tag, err := r.pool.Exec(ctx, `DELETE FROM job_messages WHERE id IN (
			SELECT id FROM job_messages WHERE created_at < $1 ORDER BY created_at LIMIT $2)`, cutoff, purgeBatch)
		if err != nil {
			return total, fmt.Errorf("purge messages: %w", err)
		}
		total += tag.RowsAffected()
		if tag.RowsAffected() < purgeBatch {
			return total, nil
		}
	}
}

// RunRetention deletes messages older than days, hourly. 0 keeps them.
func (r *Repo) RunRetention(ctx context.Context, days int, log *slog.Logger) {
	if days <= 0 {
		return
	}
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	for {
		n, err := r.Purge(ctx, time.Now().AddDate(0, 0, -days))
		if err != nil && ctx.Err() == nil {
			log.WarnContext(ctx, "message retention", "err", err)
		} else if n > 0 {
			log.InfoContext(ctx, "old messages deleted", "count", n)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
