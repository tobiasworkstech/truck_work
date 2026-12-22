-- Job → (customer, driver) ownership mapping, maintained by consuming
-- jobs.created (customer) and jobs.assigned (driver) from the JOBS
-- stream. tracking-svc has no synchronous access to dispatch-svc, so
-- this projection is what lets GET /tracking/history/{job_id} verify
-- that a driver/customer caller actually owns the job they're asking
-- about. Rows are upserted idempotently — JetStream at-least-once
-- redelivery is harmless.
CREATE TABLE IF NOT EXISTS tracking_job_access (
    job_id      UUID PRIMARY KEY,
    customer_id UUID,
    driver_id   UUID,
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
