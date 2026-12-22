ALTER TABLE payouts ADD COLUMN IF NOT EXISTS paid_at TIMESTAMPTZ;

DO $$
BEGIN
  IF NOT EXISTS (
    SELECT 1 FROM pg_constraint WHERE conname = 'payouts_status_check'
  ) THEN
    ALTER TABLE payouts ADD CONSTRAINT payouts_status_check
      CHECK (status IN ('draft', 'pending', 'paid', 'cancelled'));
  END IF;
END $$;
