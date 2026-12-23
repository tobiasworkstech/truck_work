-- The transactional outbox every publishing service shares (pkg/events).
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
CREATE INDEX IF NOT EXISTS outbox_events_pending_idx
    ON outbox_events (source, created_at)
    WHERE published_at IS NULL;
