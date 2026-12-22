ALTER TABLE jobs DROP CONSTRAINT IF EXISTS jobs_status_check;

ALTER TABLE jobs ADD CONSTRAINT jobs_status_check
CHECK (status IN ('pending','assigned','offered','accepted','rejected','en_route','on_site','completed','cancelled'));
