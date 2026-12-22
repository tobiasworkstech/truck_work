-- Geofencing: a registry of polygons + per-(driver, job) state so each
-- ping can diff against the previous one and emit enter/exit events
-- only at zone transitions. PostGIS GEOGRAPHY (not GEOMETRY) so
-- ST_Covers measures the right distance on a sphere — small zones
-- near the poles or across the antimeridian behave correctly.

CREATE TABLE IF NOT EXISTS geofence (
    id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    label       TEXT NOT NULL,
    -- Polygon stored as geography so containment uses spherical
    -- distance; the GiST index supports ST_Covers / ST_Intersects
    -- predicates the ping path runs.
    polygon     GEOGRAPHY(POLYGON, 4326) NOT NULL,
    -- NULL polygon is fence-wide ("HQ", "downtown LA"); non-NULL is
    -- scoped to one job's pickup/dropoff and gets cleaned up when
    -- the job completes.
    job_id      UUID,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS geofence_polygon_gix ON geofence USING GIST (polygon);
CREATE INDEX IF NOT EXISTS geofence_job_idx
    ON geofence (job_id) WHERE job_id IS NOT NULL;

-- driver_zone_state remembers the set of zones the driver was in at
-- their previous ping. Without this we'd have to re-derive the set
-- from the previous location_history row + every fence on every
-- ping. The state row is keyed on (driver_id, job_id) so the same
-- driver running two jobs concurrently doesn't share state.
CREATE TABLE IF NOT EXISTS driver_zone_state (
    driver_id   UUID NOT NULL,
    job_id      UUID NOT NULL,
    zone_ids    UUID[] NOT NULL DEFAULT '{}',
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (driver_id, job_id)
);
