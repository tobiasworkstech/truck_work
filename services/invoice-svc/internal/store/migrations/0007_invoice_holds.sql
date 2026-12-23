-- A disputed ticket holds its job's invoice (FEAT-30). Kept by job, so that a
-- dispute arriving before the invoice exists still holds it. resolved is final:
-- a late or repeated dispute event cannot hold the invoice again.
CREATE TABLE IF NOT EXISTS invoice_job_holds (
    job_id     UUID PRIMARY KEY,
    disputed   BOOLEAN NOT NULL DEFAULT false,
    resolved   BOOLEAN NOT NULL DEFAULT false,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
