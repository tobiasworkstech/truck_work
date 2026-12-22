CREATE TABLE IF NOT EXISTS jobs (
    id            UUID PRIMARY KEY,
    customer_id   UUID NOT NULL,
    driver_id     UUID,
    status        TEXT NOT NULL CHECK (status IN ('pending','assigned','en_route','on_site','completed','cancelled')),
    pickup        TEXT NOT NULL,
    dropoff       TEXT NOT NULL,
    scheduled_at  TIMESTAMPTZ NOT NULL,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS jobs_status_idx ON jobs (status);
CREATE INDEX IF NOT EXISTS jobs_driver_idx ON jobs (driver_id) WHERE driver_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS jobs_customer_idx ON jobs (customer_id);
