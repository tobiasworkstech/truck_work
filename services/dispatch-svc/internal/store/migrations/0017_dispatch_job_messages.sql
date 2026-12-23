-- Messages between staff and the driver of a job (FEAT-29).
CREATE TABLE IF NOT EXISTS job_messages (
    id              UUID PRIMARY KEY,
    job_id          UUID NOT NULL REFERENCES jobs(id) ON DELETE CASCADE,
    sender          TEXT NOT NULL CHECK (sender IN ('staff','driver')),
    sender_sub      TEXT NOT NULL DEFAULT '',
    sender_name     TEXT NOT NULL DEFAULT '',
    body            TEXT NOT NULL,
    idempotency_key UUID,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    UNIQUE (job_id, sender_sub, idempotency_key)
);
CREATE INDEX IF NOT EXISTS job_messages_job_idx ON job_messages (job_id, created_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS job_messages_age_idx ON job_messages (created_at);

-- How far each user has read a job's messages.
CREATE TABLE IF NOT EXISTS job_message_reads (
    job_id       UUID NOT NULL REFERENCES jobs(id) ON DELETE CASCADE,
    reader       TEXT NOT NULL,
    last_read_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (job_id, reader)
);

-- Since when the job's current driver has had it: they see no earlier message.
-- NULL on jobs given out before this, which have no messages.
ALTER TABLE jobs ADD COLUMN IF NOT EXISTS driver_since TIMESTAMPTZ;
