DO $$
BEGIN
  IF NOT EXISTS (
    SELECT 1 FROM pg_constraint WHERE conname = 'invoices_job_id_unique'
  ) THEN
    ALTER TABLE invoices ADD CONSTRAINT invoices_job_id_unique UNIQUE (job_id);
  END IF;
END $$;
