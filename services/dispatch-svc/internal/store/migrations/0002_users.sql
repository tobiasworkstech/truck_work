CREATE TABLE IF NOT EXISTS customers (
    id            UUID PRIMARY KEY,
    name          TEXT NOT NULL,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS drivers (
    id            UUID PRIMARY KEY,
    name          TEXT NOT NULL,
    status        TEXT NOT NULL DEFAULT 'available',
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Note: We can add foreign keys to jobs later if needed, but for MVP it's not strictly necessary. 
-- Let's add them for referential integrity.
ALTER TABLE jobs ADD CONSTRAINT fk_jobs_customer FOREIGN KEY (customer_id) REFERENCES customers(id) ON DELETE RESTRICT;
ALTER TABLE jobs ADD CONSTRAINT fk_jobs_driver FOREIGN KEY (driver_id) REFERENCES drivers(id) ON DELETE SET NULL;
