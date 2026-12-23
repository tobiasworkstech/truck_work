-- What an arrival estimate needs, and the order of the events that feed the
-- projection: assign_seq and status_seq drop an event older than one applied.
ALTER TABLE tracking_job_access ADD COLUMN IF NOT EXISTS pickup_lat  DOUBLE PRECISION;
ALTER TABLE tracking_job_access ADD COLUMN IF NOT EXISTS pickup_lng  DOUBLE PRECISION;
ALTER TABLE tracking_job_access ADD COLUMN IF NOT EXISTS dropoff_lat DOUBLE PRECISION;
ALTER TABLE tracking_job_access ADD COLUMN IF NOT EXISTS dropoff_lng DOUBLE PRECISION;
ALTER TABLE tracking_job_access ADD COLUMN IF NOT EXISTS status      TEXT;
ALTER TABLE tracking_job_access ADD COLUMN IF NOT EXISTS status_seq  BIGINT NOT NULL DEFAULT 0;
ALTER TABLE tracking_job_access ADD COLUMN IF NOT EXISTS assign_seq  BIGINT NOT NULL DEFAULT 0;

-- Jobs already under way were announced before these columns existed. Fill
-- them from dispatch's tables where they are in the same database.
DO $$
BEGIN
  IF to_regclass('public.job_events') IS NOT NULL THEN
    UPDATE tracking_job_access a SET
      pickup_lat = j.pickup_lat, pickup_lng = j.pickup_lng,
      dropoff_lat = j.dropoff_lat, dropoff_lng = j.dropoff_lng,
      status = j.status,
      status_seq = COALESCE((SELECT max(e.id) FROM job_events e WHERE e.job_id = j.id), 0)
    FROM jobs j WHERE j.id = a.job_id;
  END IF;
END $$;
