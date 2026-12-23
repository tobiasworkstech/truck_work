-- Problems reported from the road.
CREATE TABLE IF NOT EXISTS job_incidents (
    id              UUID PRIMARY KEY,
    job_id          UUID NOT NULL REFERENCES jobs(id) ON DELETE CASCADE,
    driver_id       UUID,               -- who had the job when it was reported
    kind            TEXT NOT NULL CHECK (kind IN ('delay','breakdown','site_closed','load_refused','other')),
    note            TEXT NOT NULL DEFAULT '',
    photo_key       TEXT,
    status          TEXT NOT NULL DEFAULT 'open' CHECK (status IN ('open','resolved')),
    reported_by     TEXT NOT NULL DEFAULT '',
    idempotency_key UUID,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    resolved_at     TIMESTAMPTZ,
    resolved_note   TEXT NOT NULL DEFAULT '',
    resolved_by     TEXT,
    UNIQUE (job_id, reported_by, idempotency_key)
);
CREATE INDEX IF NOT EXISTS job_incidents_job_idx ON job_incidents (job_id, created_at);
CREATE INDEX IF NOT EXISTS job_incidents_status_idx ON job_incidents (status, created_at DESC, id DESC);
