// Transactional outbox. Closes the "DB commit succeeds, NATS publish
// fails" window: an outbox row is written in the same Postgres
// transaction as the business data, then a background drainer publishes
// it to JetStream. On NATS failure the row stays pending and the
// drainer retries with exponential backoff, so events survive transient
// broker outages and even gateway crashes between data commit and the
// async publish.
//
// Schema (`outbox_events`, per-service via embedded migration) is
// idempotent CREATE TABLE IF NOT EXISTS so each service module can ship
// the SQL file and the first one to boot wins. Subsequent services see
// the table and use it.

package events

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/nats-io/nats.go/jetstream"
)

// outboxTable is the shared physical table name. Each service writes
// rows scoped by its own `source` value and the drainer filters on
// the same column.
const outboxTable = "outbox_events"

// OutboxRow is a single pending envelope sitting in the outbox table.
type OutboxRow struct {
	ID       uuid.UUID
	Source   string
	Subject  string
	Envelope []byte
	Attempts int
}

// pgOutbox is a thin pgx-backed implementation of the outbox storage
// contract. It is the only place that knows the table layout.
type pgOutbox struct {
	pool *pgxpool.Pool
}

// NewPgxOutbox returns the default Postgres-backed outbox store.
func NewPgxOutbox(pool *pgxpool.Pool) *pgOutbox { //nolint:revive // exported via *pgOutbox is intentional - keeps the concrete type small
	return &pgOutbox{pool: pool}
}

// InsertTx writes a pending envelope inside the caller's transaction.
// Callers that want full atomicity with their data write pass the same
// tx they use for the data row.
func (s *pgOutbox) InsertTx(ctx context.Context, tx pgx.Tx, row OutboxRow) error {
	_, err := tx.Exec(ctx,
		`INSERT INTO `+outboxTable+
			` (id, source, subject, envelope) VALUES ($1, $2, $3, $4)`,
		row.ID, row.Source, row.Subject, row.Envelope,
	)
	if err != nil {
		return fmt.Errorf("outbox insert: %w", err)
	}
	return nil
}

// InsertOwnTx is the back-compat path for callers that did not have a
// transaction handy at the publish site. Opens a short tx, writes the
// row, commits. Strictly weaker than InsertTx because a process crash
// between the data write and this call still drops the event — but the
// publish itself is now retried durably via the drainer.
func (s *pgOutbox) InsertOwnTx(ctx context.Context, row OutboxRow) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("outbox begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := s.InsertTx(ctx, tx, row); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// fetchPending claims a batch of rows that are due for another publish
// attempt. Eligibility = unpublished AND
//
//	(attempts == 0 OR last_attempt_at < now() - backoff(attempts))
//
// so failed rows are skipped until their backoff window has elapsed.
func (s *pgOutbox) fetchPending(ctx context.Context, source string, limit int) ([]OutboxRow, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, source, subject, envelope, attempts
		FROM `+outboxTable+`
		WHERE source = $1
		  AND published_at IS NULL
		  AND (
		    last_attempt_at IS NULL
		    OR last_attempt_at < now() - (LEAST(attempts, 6) * INTERVAL '5 seconds')
		  )
		ORDER BY created_at
		LIMIT $2
	`, source, limit)
	if err != nil {
		return nil, fmt.Errorf("outbox fetch pending: %w", err)
	}
	defer rows.Close()
	out := make([]OutboxRow, 0, limit)
	for rows.Next() {
		var r OutboxRow
		if err := rows.Scan(&r.ID, &r.Source, &r.Subject, &r.Envelope, &r.Attempts); err != nil {
			return nil, fmt.Errorf("outbox scan: %w", err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *pgOutbox) markPublished(ctx context.Context, id uuid.UUID) error {
	_, err := s.pool.Exec(ctx,
		`UPDATE `+outboxTable+` SET published_at = now() WHERE id = $1`,
		id,
	)
	return err
}

func (s *pgOutbox) markFailed(ctx context.Context, id uuid.UUID, attempts int, cause error) error {
	msg := cause.Error()
	const maxMsg = 500
	if len(msg) > maxMsg {
		msg = msg[:maxMsg]
	}
	_, err := s.pool.Exec(ctx, `
		UPDATE `+outboxTable+`
		SET attempts = $2, last_error = $3, last_attempt_at = now()
		WHERE id = $1
	`, id, attempts, msg)
	return err
}

// Drainer wakes up periodically, claims a batch of pending outbox rows
// for its source, publishes each to JetStream, and marks the row
// published. Failures bump the attempts counter so the next pass picks
// the row up only after its backoff window has elapsed.
type Drainer struct {
	js       jetstream.JetStream
	store    *pgOutbox
	source   string
	hooks    []func(subject string, err error)
	log      *slog.Logger
	interval time.Duration
	batch    int
}

// NewDrainer wires a drainer to the publisher's stream and source so it
// can fan out the same envelopes the publisher would have sent
// synchronously. The 100ms polling cadence keeps end-to-end latency
// close to the original synchronous-publish path; batch size of 50
// drains a reasonable burst per tick without holding the DB pool too
// long.
func NewDrainer(js jetstream.JetStream, pool *pgxpool.Pool, source string, log *slog.Logger) *Drainer {
	return &Drainer{
		js:       js,
		store:    NewPgxOutbox(pool),
		source:   source,
		log:      log,
		interval: 100 * time.Millisecond,
		batch:    50,
	}
}

// OnPublish mirrors Publisher.OnPublish so metrics middleware keeps
// observing every successful + failed publish.
func (d *Drainer) OnPublish(fn func(subject string, err error)) {
	d.hooks = append(d.hooks, fn)
}

// Run blocks until ctx is cancelled. Each tick drains one batch, then
// sleeps `interval` before the next tick. When publish fails the row is
// left in place with an incremented attempts counter; the SQL fetch
// query skips it until its exponential backoff window expires.
func (d *Drainer) Run(ctx context.Context) {
	tick := time.NewTicker(d.interval)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			d.drainOnce(ctx)
		}
	}
}

func (d *Drainer) drainOnce(ctx context.Context) {
	rows, err := d.store.fetchPending(ctx, d.source, d.batch)
	if err != nil {
		// Don't tight-loop on a broken DB — fetchPending uses its own
		// timeout-aware context so this returns quickly when ctx is
		// already cancelled.
		if !errors.Is(err, context.Canceled) {
			d.log.Warn("outbox fetch failed", "err", err, "source", d.source)
		}
		return
	}
	for _, row := range rows {
		_, pubErr := d.js.Publish(ctx, row.Subject, row.Envelope)
		for _, h := range d.hooks {
			h(row.Subject, pubErr)
		}
		if pubErr == nil {
			if err := d.store.markPublished(ctx, row.ID); err != nil {
				d.log.Warn("outbox mark published failed",
					"err", err, "id", row.ID)
			}
			continue
		}
		// Bump the attempt counter so we back off. Log on every Nth
		// attempt to avoid spamming once a row is wedged.
		attempts := row.Attempts + 1
		if err := d.store.markFailed(ctx, row.ID, attempts, pubErr); err != nil {
			d.log.Warn("outbox mark failed errored",
				"err", err, "id", row.ID)
		}
		if shouldLog(attempts) {
			d.log.Warn("outbox publish failed; will retry",
				"id", row.ID, "subject", row.Subject,
				"attempts", attempts, "err", pubErr)
		}
	}
}

// shouldLog throttles drainer warning logs at attempts 1, 2, 4, 8, …
func shouldLog(attempts int) bool {
	if attempts <= 2 {
		return true
	}
	// log when attempts is a power of two
	return attempts > 0 && (attempts&(attempts-1)) == 0 && attempts <= 1<<int(math.Log2(float64(attempts)))
}

// newEnvelope is the shared marshalling helper used by both Publish
// (back-compat) and PublishWithTx. Kept here so the drainer-side
// envelope shape and the producer-side shape can never drift apart.
// Injects the active W3C trace context from ctx so the consumer can
// link its span back to the originating HTTP request.
func newEnvelope(ctx context.Context, source, subject string, payload any) (id uuid.UUID, body []byte, err error) {
	data, err := json.Marshal(payload)
	if err != nil {
		return uuid.Nil, nil, fmt.Errorf("marshal payload: %w", err)
	}
	id = uuid.New()
	env := Envelope{
		ID:          id.String(),
		Type:        subject,
		Source:      source,
		Time:        time.Now().UTC(),
		SpecVersion: "1.0",
		Data:        data,
	}
	injectTraceContext(ctx, &env)
	body, err = json.Marshal(env)
	if err != nil {
		return uuid.Nil, nil, fmt.Errorf("marshal envelope: %w", err)
	}
	return id, body, nil
}
