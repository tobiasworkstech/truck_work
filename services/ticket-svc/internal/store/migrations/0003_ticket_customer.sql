-- Customers need to access their own tickets (photos, route distance/duration,
-- notes). Up to now ticket-svc only knew the driver_id, so a customer→ticket
-- ownership check required calling dispatch-svc at runtime. Persist the
-- customer_id alongside driver_id so ticket-svc can authorize locally.
--
-- Backfill from existing rows is best-effort via the jobs table living in the
-- same Postgres (single shared database). New rows are populated from the
-- jobs.assigned event payload (CustomerID added to events.JobAssigned).

ALTER TABLE tickets ADD COLUMN IF NOT EXISTS customer_id UUID;

UPDATE tickets t
   SET customer_id = j.customer_id
  FROM jobs j
 WHERE t.job_id = j.id
   AND t.customer_id IS NULL;

CREATE INDEX IF NOT EXISTS tickets_customer_idx ON tickets (customer_id) WHERE customer_id IS NOT NULL;
