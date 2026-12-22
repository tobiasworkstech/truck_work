CREATE EXTENSION IF NOT EXISTS postgis;

CREATE TABLE IF NOT EXISTS location_history (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    job_id UUID NOT NULL,
    driver_id UUID NOT NULL,
    geom GEOMETRY(Point, 4326) NOT NULL,
    accuracy DOUBLE PRECISION,
    heading DOUBLE PRECISION,
    speed DOUBLE PRECISION,
    pinged_at TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS location_history_job_idx ON location_history(job_id, pinged_at DESC);
CREATE INDEX IF NOT EXISTS location_history_driver_idx ON location_history(driver_id, pinged_at DESC);
CREATE INDEX IF NOT EXISTS location_history_geom_idx ON location_history USING GIST (geom);
