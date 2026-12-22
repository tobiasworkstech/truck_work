-- Job → assigned-driver projection, maintained from jobs.assigned and
-- jobs.completed. payout-svc has no synchronous access to dispatch-svc,
-- so this is what lets manual POST /payouts verify that the named
-- driver is actually the one assigned to the named job. Upserts are
-- idempotent; JetStream at-least-once redelivery is harmless.
CREATE TABLE IF NOT EXISTS payout_job_drivers (
    job_id     UUID PRIMARY KEY,
    driver_id  UUID NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
