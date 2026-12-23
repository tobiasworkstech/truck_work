-- Job timeline: one row per transition, written in the transaction that makes
-- the transition. Jobs that already exist are not backfilled.
CREATE TABLE IF NOT EXISTS job_events (
    id          BIGSERIAL PRIMARY KEY,
    job_id      UUID NOT NULL REFERENCES jobs(id) ON DELETE CASCADE,
    from_status TEXT NOT NULL,           -- '' on the creation row
    to_status   TEXT NOT NULL,
    actor_sub   TEXT,
    actor_role  TEXT NOT NULL CHECK (actor_role IN ('staff','driver','system')),
    driver_id   UUID,
    reason      TEXT,
    note        TEXT,
    at          TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp()
);

CREATE INDEX IF NOT EXISTS job_events_job_idx ON job_events (job_id, id);
