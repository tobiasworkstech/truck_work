CREATE TABLE IF NOT EXISTS tickets (
    id           UUID PRIMARY KEY,
    job_id       UUID NOT NULL UNIQUE,
    driver_id    UUID NOT NULL,
    status       TEXT NOT NULL CHECK (status IN ('pending','in_progress','completed')),
    notes        TEXT NOT NULL DEFAULT '',
    photo_keys   TEXT[] NOT NULL DEFAULT '{}',
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    completed_at TIMESTAMPTZ
);

CREATE INDEX IF NOT EXISTS tickets_status_idx ON tickets (status);
CREATE INDEX IF NOT EXISTS tickets_driver_idx ON tickets (driver_id);
