-- Truck Work — postgres bootstrap. Runs once on a clean data dir; the
-- volume keeps state across container restarts, so existing dev DBs need
-- the grafana_ro section applied manually (see README "Postgres
-- read-only role for Grafana"). Re-running everything here is safe — each
-- statement is idempotent.

CREATE DATABASE keycloak;

-- Read-only role used by the Grafana Postgres datasource. No DDL, no DML,
-- only SELECT — so a misconfigured panel query can never drop a table.
-- `truckwork` is the owner so it can grant USAGE on the schema.
DO $$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'grafana_ro') THEN
    CREATE ROLE grafana_ro LOGIN PASSWORD 'grafana_ro';
  END IF;
END $$;

GRANT CONNECT ON DATABASE truckwork TO grafana_ro;

\connect truckwork

GRANT USAGE ON SCHEMA public TO grafana_ro;
GRANT SELECT ON ALL TABLES IN SCHEMA public TO grafana_ro;
-- Future tables created by the service migrations also get SELECT for
-- grafana_ro automatically.
ALTER DEFAULT PRIVILEGES IN SCHEMA public
  GRANT SELECT ON TABLES TO grafana_ro;
