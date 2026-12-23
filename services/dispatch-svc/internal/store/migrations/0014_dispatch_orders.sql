-- Orders: N loads of one haul, and schedules that repeat them.
CREATE TABLE IF NOT EXISTS order_schedules (
    id          UUID PRIMARY KEY,
    customer_id UUID NOT NULL REFERENCES customers(id) ON DELETE RESTRICT,
    template    JSONB NOT NULL,
    weekdays    INT[] NOT NULL,          -- 1 = Monday .. 7 = Sunday
    local_time  TEXT NOT NULL,           -- HH:MM in timezone
    timezone    TEXT NOT NULL,           -- IANA name
    start_date  DATE NOT NULL,
    end_date    DATE,
    active      BOOLEAN NOT NULL DEFAULT true,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS orders (
    id            UUID PRIMARY KEY,
    customer_id   UUID NOT NULL REFERENCES customers(id) ON DELETE RESTRICT,
    pickup        TEXT NOT NULL,
    pickup_lat    DOUBLE PRECISION,
    pickup_lng    DOUBLE PRECISION,
    dropoff       TEXT NOT NULL,
    dropoff_lat   DOUBLE PRECISION,
    dropoff_lng   DOUBLE PRECISION,
    material      TEXT NOT NULL DEFAULT '',
    notes         TEXT NOT NULL DEFAULT '',
    loads_ordered INT NOT NULL CHECK (loads_ordered BETWEEN 1 AND 200),
    scheduled_at  TIMESTAMPTZ NOT NULL,
    status        TEXT NOT NULL DEFAULT 'open' CHECK (status IN ('open','completed','cancelled')),
    schedule_id   UUID REFERENCES order_schedules(id) ON DELETE SET NULL,
    run_date      DATE,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    -- One order per schedule and day, whichever replica gets there first.
    UNIQUE (schedule_id, run_date)
);
CREATE INDEX IF NOT EXISTS orders_customer_idx ON orders (customer_id, created_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS orders_created_idx ON orders (created_at DESC, id DESC);

ALTER TABLE jobs ADD COLUMN IF NOT EXISTS order_id UUID REFERENCES orders(id) ON DELETE SET NULL;
ALTER TABLE jobs ADD COLUMN IF NOT EXISTS load_number INT;
ALTER TABLE jobs ADD COLUMN IF NOT EXISTS material TEXT;
CREATE INDEX IF NOT EXISTS jobs_order_idx ON jobs (order_id) WHERE order_id IS NOT NULL;
