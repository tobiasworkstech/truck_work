// Package audit is the immutable "who-did-what-when" trail for
// state-mutating admin actions across the platform. Today slog records
// technical events with a `service` label; that's good for debugging
// but loses the actor — and once the bytes are gone they're gone.
// Audit rows live in their own table so a compliance reader can answer
// "show me everything alice@truckwork.local did to job 42" with one
// indexed query, and rows commit inside the same Service-level tx as
// the data write so an audit entry can never exist for an action that
// rolled back (and vice versa).
package audit

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/tobiasworkstech/truck_work/pkg/auth"
)

// Entry is one row in audit_log. Before/After are arbitrary JSON
// snapshots of the resource state on either side of the action; either
// (or both) may be nil for actions where one side is undefined
// (create has no Before, delete has no After).
type Entry struct {
	Action     string         // "job.assign", "payout.mark_paid", …
	Resource   string         // "job", "payout", …
	ResourceID uuid.UUID      // primary key of the affected row
	Before     any            // marshalled to JSONB; nil → SQL NULL
	After      any            // marshalled to JSONB; nil → SQL NULL
	Metadata   map[string]any // request-scope context (ip, route, etc.); optional
}

// Recorder writes audit entries to the shared audit_log table. One
// Recorder instance per service is enough — no per-call state.
type Recorder struct {
	source string
}

// NewRecorder labels every entry with the originating service so cross-
// service reads can filter to "what did ticket-svc do" quickly.
func NewRecorder(source string) *Recorder {
	return &Recorder{source: source}
}

// WriteTx inserts the audit row inside the caller's transaction. If
// the tx rolls back the audit entry rolls back with it; if it commits
// the entry is durable.
//
// Pulls the actor identity (`sub`, roles) from auth.ClaimsFromContext
// — when no JWT is in context (auth disabled in dev, or an internal
// caller) we still record the action with `actor_sub = "anonymous"` so
// downstream queries can spot unattributed entries instead of having
// audit gaps.
func (r *Recorder) WriteTx(ctx context.Context, tx pgx.Tx, e Entry) error {
	beforeJSON, err := marshalNullable(e.Before)
	if err != nil {
		return fmt.Errorf("audit before: %w", err)
	}
	afterJSON, err := marshalNullable(e.After)
	if err != nil {
		return fmt.Errorf("audit after: %w", err)
	}
	metadataJSON, err := marshalNullable(e.Metadata)
	if err != nil {
		return fmt.Errorf("audit metadata: %w", err)
	}

	actorSub := "anonymous"
	var actorRoles []string
	if c, ok := auth.ClaimsFromContext(ctx); ok && c != nil {
		actorSub = c.Subject
		actorRoles = c.RealmAccess.Roles
	}

	_, err = tx.Exec(ctx, `
		INSERT INTO audit_log
		    (id, source, actor_sub, actor_roles, action, resource, resource_id, before, after, metadata)
		VALUES
		    ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
	`,
		uuid.New(), r.source, actorSub, actorRoles,
		e.Action, e.Resource, e.ResourceID,
		beforeJSON, afterJSON, metadataJSON,
	)
	if err != nil {
		return fmt.Errorf("insert audit_log: %w", err)
	}
	return nil
}

// marshalNullable returns nil bytes for nil inputs so the JSONB column
// stores SQL NULL instead of the literal JSON `null`. Callers can
// then distinguish "we didn't record this side" from "the resource
// had no value here."
func marshalNullable(v any) ([]byte, error) {
	if v == nil {
		return nil, nil
	}
	return json.Marshal(v)
}
