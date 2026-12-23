-- Offers may expire. Both columns are NULL when the job is not offered, and
-- offer_expires_at also when expiry is off.
ALTER TABLE jobs
    ADD COLUMN IF NOT EXISTS offered_at       TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS offer_expires_at TIMESTAMPTZ;

CREATE INDEX IF NOT EXISTS jobs_offer_expiry_idx
    ON jobs (offer_expires_at) WHERE status = 'offered';
