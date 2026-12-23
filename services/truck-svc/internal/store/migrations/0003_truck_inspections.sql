-- Vehicle checks before and after a shift (FEAT-28). A simple checklist, not a
-- legal compliance record.
CREATE TABLE IF NOT EXISTS truck_inspections (
    id              UUID PRIMARY KEY,
    truck_id        UUID NOT NULL REFERENCES trucks(id) ON DELETE CASCADE,
    driver_id       UUID,               -- NULL when staff recorded it
    kind            TEXT NOT NULL CHECK (kind IN ('pre','post')),
    items           JSONB NOT NULL,
    defects         INT NOT NULL DEFAULT 0,
    unsafe          BOOLEAN NOT NULL DEFAULT false,
    note            TEXT NOT NULL DEFAULT '',
    submitted_by    TEXT NOT NULL DEFAULT '',
    idempotency_key UUID,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    UNIQUE (truck_id, submitted_by, idempotency_key)
);
CREATE INDEX IF NOT EXISTS truck_inspections_truck_idx ON truck_inspections (truck_id, created_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS trucks_driver_idx ON trucks (driver_id);
