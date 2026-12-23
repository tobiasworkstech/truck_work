-- Trip expenses and settlement adjustments (FEAT-31, FEAT-32).

-- "job" is a job's one payout; "expenses" carries only approved expenses of a
-- driver whose job payout cannot take them (reassigned or cancelled job).
ALTER TABLE payouts ADD COLUMN IF NOT EXISTS kind TEXT NOT NULL DEFAULT 'job'
    CHECK (kind IN ('job','expenses'));
ALTER TABLE payouts DROP CONSTRAINT IF EXISTS payouts_job_id_unique;
CREATE UNIQUE INDEX IF NOT EXISTS payouts_one_job_payout ON payouts (job_id) WHERE kind = 'job';
CREATE INDEX IF NOT EXISTS payouts_job_idx ON payouts (job_id);
CREATE INDEX IF NOT EXISTS payouts_paid_idx ON payouts (driver_id, paid_at) WHERE status = 'paid';

CREATE TABLE IF NOT EXISTS expenses (
    id              UUID PRIMARY KEY,
    driver_id       UUID NOT NULL,
    job_id          UUID NOT NULL,
    kind            TEXT NOT NULL CHECK (kind IN ('fuel','toll','scale','other')),
    amount_cents    BIGINT NOT NULL CHECK (amount_cents BETWEEN 1 AND 1000000),
    note            TEXT NOT NULL DEFAULT '',
    receipt_key     TEXT,
    status          TEXT NOT NULL DEFAULT 'submitted' CHECK (status IN ('submitted','approved','rejected')),
    -- The payout that pays it. One payout at most, so it is never paid twice.
    payout_id       UUID REFERENCES payouts(id),
    idempotency_key UUID,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    decided_at      TIMESTAMPTZ,
    decided_by      TEXT,
    decision_note   TEXT NOT NULL DEFAULT '',
    CHECK (payout_id IS NULL OR status = 'approved'),
    UNIQUE (driver_id, idempotency_key)
);
CREATE INDEX IF NOT EXISTS expenses_list_idx ON expenses (created_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS expenses_driver_idx ON expenses (driver_id, created_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS expenses_job_idx ON expenses (job_id);
CREATE INDEX IF NOT EXISTS expenses_payout_idx ON expenses (payout_id) WHERE payout_id IS NOT NULL;

CREATE TABLE IF NOT EXISTS payout_cancelled_jobs (
    job_id UUID PRIMARY KEY
);

-- Shown on statements only; never sent to the bank.
CREATE TABLE IF NOT EXISTS settlement_adjustments (
    id           UUID PRIMARY KEY,
    driver_id    UUID NOT NULL,
    amount_cents BIGINT NOT NULL CHECK (amount_cents <> 0),
    reason       TEXT NOT NULL,
    entry_date   DATE NOT NULL,
    created_by   TEXT NOT NULL DEFAULT '',
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS settlement_adjustments_idx ON settlement_adjustments (driver_id, entry_date);
