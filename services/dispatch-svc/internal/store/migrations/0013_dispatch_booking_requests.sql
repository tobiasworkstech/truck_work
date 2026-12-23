CREATE TABLE IF NOT EXISTS booking_requests (
    id                UUID PRIMARY KEY,
    customer_id       UUID NOT NULL REFERENCES customers(id) ON DELETE RESTRICT,
    pickup            TEXT NOT NULL,
    pickup_lat        DOUBLE PRECISION,
    pickup_lng        DOUBLE PRECISION,
    dropoff           TEXT NOT NULL,
    dropoff_lat       DOUBLE PRECISION,
    dropoff_lng       DOUBLE PRECISION,
    material          TEXT NOT NULL DEFAULT '',
    notes             TEXT NOT NULL DEFAULT '',
    requested_at_time TIMESTAMPTZ NOT NULL,
    status            TEXT NOT NULL DEFAULT 'pending'
                      CHECK (status IN ('pending','approved','declined','withdrawn')),
    decline_reason    TEXT NOT NULL DEFAULT '',
    job_id            UUID UNIQUE REFERENCES jobs(id) ON DELETE SET NULL,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    decided_at        TIMESTAMPTZ,
    decided_by        TEXT
);

CREATE INDEX IF NOT EXISTS booking_requests_customer_idx
    ON booking_requests (customer_id, created_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS booking_requests_status_idx
    ON booking_requests (status, created_at DESC, id DESC);
