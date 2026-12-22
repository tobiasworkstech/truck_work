-- Immutable trail of state-mutating admin actions. Shared table —
-- the first service to boot wins the CREATE TABLE; the rest see the
-- table already exists. IF NOT EXISTS makes the race safe; pkg/migrate
-- also takes pg_advisory_lock so concurrent boots serialize.
CREATE TABLE IF NOT EXISTS audit_log (
    id           UUID PRIMARY KEY,
    source       TEXT NOT NULL,           -- emitting service name
    actor_sub    TEXT NOT NULL,           -- JWT sub; "anonymous" when no JWT in ctx
    actor_roles  TEXT[],
    action       TEXT NOT NULL,           -- "job.assign", "payout.mark_paid", ...
    resource     TEXT NOT NULL,           -- "job", "payout", ...
    resource_id  UUID NOT NULL,
    before       JSONB,
    after        JSONB,
    metadata     JSONB,
    ts           TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Indexed for the two queries that matter: "all activity on this
-- resource" and "everything this actor did."
CREATE INDEX IF NOT EXISTS audit_log_resource_idx
    ON audit_log (resource, resource_id, ts DESC);
CREATE INDEX IF NOT EXISTS audit_log_actor_idx
    ON audit_log (actor_sub, ts DESC);
