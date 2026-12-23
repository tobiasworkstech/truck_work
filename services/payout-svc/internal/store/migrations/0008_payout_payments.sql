-- Attempts to pay a payout through a payment provider (FEAT-33). The bank is
-- SIMULATED; no account or card data is stored.
CREATE TABLE IF NOT EXISTS payout_payments (
    id                   UUID PRIMARY KEY,
    subject_id           UUID NOT NULL REFERENCES payouts(id),
    provider_transfer_id TEXT UNIQUE,
    amount_cents         BIGINT NOT NULL CHECK (amount_cents > 0),
    state                TEXT NOT NULL CHECK (state IN ('processing','settled','failed','returned')),
    prev_status          TEXT NOT NULL,
    party_id             TEXT NOT NULL,
    failure_code         TEXT,
    idempotency_key      TEXT NOT NULL UNIQUE,
    client_key           TEXT,
    created_at           TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at           TIMESTAMPTZ NOT NULL DEFAULT now(),
    next_check_at        TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Never two payments under way or settled for one payout.
CREATE UNIQUE INDEX IF NOT EXISTS payout_payments_one_active
    ON payout_payments (subject_id) WHERE state IN ('processing','settled');
CREATE UNIQUE INDEX IF NOT EXISTS payout_payments_client_key
    ON payout_payments (subject_id, client_key) WHERE client_key IS NOT NULL;
CREATE INDEX IF NOT EXISTS payout_payments_subject_idx
    ON payout_payments (subject_id, created_at DESC);
CREATE INDEX IF NOT EXISTS payout_payments_due_idx
    ON payout_payments (next_check_at) WHERE state IN ('processing','settled');

CREATE TABLE IF NOT EXISTS payout_payment_events (
    event_id    TEXT PRIMARY KEY,
    received_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

ALTER TABLE payouts DROP CONSTRAINT IF EXISTS payouts_status_check;
ALTER TABLE payouts ADD CONSTRAINT payouts_status_check
    CHECK (status IN ('draft','pending','processing','paid','payment_returned','cancelled'));

-- Whether the driver in the row completed the job: a payout released by a
-- failed or returned payment then moves to that driver.
ALTER TABLE payout_job_drivers ADD COLUMN IF NOT EXISTS completed BOOLEAN NOT NULL DEFAULT false;
