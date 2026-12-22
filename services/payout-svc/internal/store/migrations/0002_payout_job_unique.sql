DO $$
BEGIN
  IF NOT EXISTS (
    SELECT 1 FROM pg_constraint WHERE conname = 'payouts_job_id_unique'
  ) THEN
    ALTER TABLE payouts ADD CONSTRAINT payouts_job_id_unique UNIQUE (job_id);
  END IF;
END $$;
