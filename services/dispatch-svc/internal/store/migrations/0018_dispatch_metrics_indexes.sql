-- For the business metrics, which count on a timer (OPS-18).
CREATE INDEX IF NOT EXISTS jobs_status_updated_idx ON jobs (status, updated_at);
CREATE INDEX IF NOT EXISTS jobs_not_picked_up_idx ON jobs (scheduled_at)
    WHERE status IN ('pending','offered','assigned','rejected','accepted','en_route');
