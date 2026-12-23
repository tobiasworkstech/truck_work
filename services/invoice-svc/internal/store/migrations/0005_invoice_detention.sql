-- A suggested waiting charge shown next to the amount. Nothing sets the amount
-- from it.
ALTER TABLE invoices ADD COLUMN IF NOT EXISTS detention_minutes INT;
ALTER TABLE invoices ADD COLUMN IF NOT EXISTS detention_suggested_cents BIGINT;
