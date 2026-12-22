-- Transactional outbox shared across services. Rows are scoped by
-- `source` so each service's drainer only publishes its own envelopes.
-- The first service to boot runs this CREATE; later services see it
-- already exists and skip via schema_migrations. The IF NOT EXISTS
-- guard makes the no-op safe even if two services race the very first
-- boot.
CREATE TABLE IF NOT EXISTS outbox_events (
    id              UUID PRIMARY KEY,
    source          TEXT NOT NULL,
    subject         TEXT NOT NULL,
    envelope        BYTEA NOT NULL,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    published_at    TIMESTAMPTZ,
    attempts        INT NOT NULL DEFAULT 0,
    last_error      TEXT,
    last_attempt_at TIMESTAMPTZ
);

-- Partial index over the only rows the drainer ever cares about.
CREATE INDEX IF NOT EXISTS outbox_events_pending_idx
    ON outbox_events (source, created_at)
    WHERE published_at IS NULL;
