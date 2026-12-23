-- Each driver's newest position, projected from tracking.pinged.
CREATE TABLE IF NOT EXISTS driver_last_position (
    driver_id UUID PRIMARY KEY,
    lat       DOUBLE PRECISION NOT NULL,
    lng       DOUBLE PRECISION NOT NULL,
    at        TIMESTAMPTZ NOT NULL
);
