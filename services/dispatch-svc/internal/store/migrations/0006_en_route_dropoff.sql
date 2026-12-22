-- Split "en_route" into two legs so the system can distinguish "driver
-- is heading to pickup" from "driver is heading to dropoff". The first
-- leg keeps using the existing `en_route` value (no row rewrite needed).
-- The second leg gets a new value, `en_route_dropoff`, which fires when
-- the driver has the pickup photos in hand and is now driving to the
-- destination.
--
-- Extending a CHECK constraint requires a drop + add (Postgres has no
-- in-place modify); we wrap it in a transaction so a half-applied
-- constraint never leaks if the migration aborts.

BEGIN;

ALTER TABLE jobs DROP CONSTRAINT IF EXISTS jobs_status_check;

ALTER TABLE jobs ADD CONSTRAINT jobs_status_check
CHECK (status IN (
    'pending',
    'assigned',
    'offered',
    'accepted',
    'rejected',
    'en_route',           -- leg 1: driving to pickup
    'on_site',            -- arrived at pickup, capturing photos
    'en_route_dropoff',   -- leg 2: driving to dropoff (NEW)
    'completed',          -- arrived at dropoff and ticket closed
    'cancelled'
));

COMMIT;
