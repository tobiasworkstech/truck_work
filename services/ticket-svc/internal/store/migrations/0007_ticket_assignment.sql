-- Who a job's ticket belongs to, from jobs.assigned and jobs.unassigned. seq
-- drops an event older than one applied; driver_id is null between them.
CREATE TABLE IF NOT EXISTS ticket_job_assignments (
    job_id     UUID PRIMARY KEY,
    driver_id  UUID,
    seq        BIGINT NOT NULL DEFAULT 0,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Set when the job was taken from the ticket's driver: they may no longer see
-- or change it.
ALTER TABLE tickets ADD COLUMN IF NOT EXISTS driver_released BOOLEAN NOT NULL DEFAULT false;
