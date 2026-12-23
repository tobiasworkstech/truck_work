-- seq drops an assignment event older than one applied; released marks a job
-- taken from its driver and not yet accepted by another.
ALTER TABLE payout_job_drivers ADD COLUMN IF NOT EXISTS seq BIGINT NOT NULL DEFAULT 0;
ALTER TABLE payout_job_drivers ADD COLUMN IF NOT EXISTS released BOOLEAN NOT NULL DEFAULT false;

-- A suggestion shown next to the amount. Nothing sets the amount from it.
ALTER TABLE payouts ADD COLUMN IF NOT EXISTS detention_minutes INT;
ALTER TABLE payouts ADD COLUMN IF NOT EXISTS detention_suggested_cents BIGINT;
