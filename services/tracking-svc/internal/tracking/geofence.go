package tracking

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Zone is the small subset of the geofence row the ping path needs.
// The full polygon never round-trips through Go — PostGIS handles
// containment server-side via the GiST index.
type Zone struct {
	ID        uuid.UUID `json:"id"`
	Label     string    `json:"label"`
	JobID     *string   `json:"job_id,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

// ZoneInput is the wire format for POST /geofences. polygon is
// GeoJSON so admin UIs can write polygons straight from Leaflet /
// Mapbox without an intermediate format.
type ZoneInput struct {
	Label   string          `json:"label"`
	Polygon json.RawMessage `json:"polygon"` // GeoJSON Polygon
	JobID   *string         `json:"job_id,omitempty"`
}

var ErrZoneNotFound = errors.New("zone not found")

// CreateZone parses the GeoJSON polygon server-side via
// ST_GeomFromGeoJSON so a malformed polygon fails on insert rather
// than at the next ping. Returns the persisted row so the caller can
// echo the assigned id back.
func (r *Repo) CreateZone(ctx context.Context, in ZoneInput) (Zone, error) {
	if in.Label == "" {
		return Zone{}, errors.New("label required")
	}
	if len(in.Polygon) == 0 {
		return Zone{}, errors.New("polygon required")
	}
	var z Zone
	err := r.pool.QueryRow(ctx, `
		INSERT INTO geofence (label, polygon, job_id)
		VALUES ($1, ST_GeomFromGeoJSON($2::text)::geography, $3::uuid)
		RETURNING id, label, job_id::text, created_at
	`, in.Label, string(in.Polygon), in.JobID).Scan(&z.ID, &z.Label, &z.JobID, &z.CreatedAt)
	if err != nil {
		return Zone{}, fmt.Errorf("insert geofence: %w", err)
	}
	return z, nil
}

// ListZones returns every fence; the table is small (admin-managed
// reference data) so no pagination needed.
func (r *Repo) ListZones(ctx context.Context) ([]Zone, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT id, label, job_id::text, created_at
		FROM geofence
		ORDER BY created_at DESC
	`)
	if err != nil {
		return nil, fmt.Errorf("list geofences: %w", err)
	}
	defer rows.Close()
	out := []Zone{}
	for rows.Next() {
		var z Zone
		if err := rows.Scan(&z.ID, &z.Label, &z.JobID, &z.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, z)
	}
	return out, rows.Err()
}

func (r *Repo) DeleteZone(ctx context.Context, id uuid.UUID) error {
	tag, err := r.pool.Exec(ctx, `DELETE FROM geofence WHERE id = $1`, id)
	if err != nil {
		return fmt.Errorf("delete geofence: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrZoneNotFound
	}
	return nil
}

// FindContainingTx returns every zone whose polygon contains the
// supplied point, filtered to fences that are either global
// (job_id IS NULL) or scoped to the supplied job_id. Runs inside the
// caller's tx so the result is consistent with the location_history
// row about to be inserted.
func (r *Repo) FindContainingTx(ctx context.Context, tx pgx.Tx, jobID uuid.UUID, lat, lng float64) ([]Zone, error) {
	rows, err := tx.Query(ctx, `
		SELECT id, label, job_id::text, created_at
		FROM geofence
		WHERE ST_Covers(
		        polygon,
		        ST_SetSRID(ST_MakePoint($1, $2), 4326)::geography
		      )
		  AND (job_id IS NULL OR job_id = $3)
	`, lng, lat, jobID)
	if err != nil {
		return nil, fmt.Errorf("find containing zones: %w", err)
	}
	defer rows.Close()
	out := []Zone{}
	for rows.Next() {
		var z Zone
		if err := rows.Scan(&z.ID, &z.Label, &z.JobID, &z.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, z)
	}
	return out, rows.Err()
}

// GetZoneStateTx returns the set of zone IDs the (driver, job) pair
// was in at their most recent ping. Empty slice when no row exists.
func (r *Repo) GetZoneStateTx(ctx context.Context, tx pgx.Tx, driverID, jobID uuid.UUID) ([]uuid.UUID, error) {
	var ids []uuid.UUID
	err := tx.QueryRow(ctx,
		`SELECT zone_ids FROM driver_zone_state WHERE driver_id = $1 AND job_id = $2`,
		driverID, jobID,
	).Scan(&ids)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get zone state: %w", err)
	}
	return ids, nil
}

// lookupZoneLabelsTx batches a label fetch for the ids in prev that
// don't appear in the ping's current zones (the "exited" set). One
// query for the whole set is cheaper than re-running ST_Covers, and
// the label fits the event payload.
func (r *Repo) lookupZoneLabelsTx(ctx context.Context, tx pgx.Tx, ids []uuid.UUID) (map[uuid.UUID]string, error) {
	out := make(map[uuid.UUID]string, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := tx.Query(ctx, `SELECT id, label FROM geofence WHERE id = ANY($1)`, ids)
	if err != nil {
		return nil, fmt.Errorf("lookup zone labels: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id uuid.UUID
		var label string
		if err := rows.Scan(&id, &label); err != nil {
			return nil, err
		}
		out[id] = label
	}
	return out, rows.Err()
}

// SetZoneStateTx upserts the post-transition zone set so the next
// ping for the same (driver, job) sees an accurate "previous" snapshot.
func (r *Repo) SetZoneStateTx(ctx context.Context, tx pgx.Tx, driverID, jobID uuid.UUID, zoneIDs []uuid.UUID) error {
	_, err := tx.Exec(ctx, `
		INSERT INTO driver_zone_state (driver_id, job_id, zone_ids, updated_at)
		VALUES ($1, $2, $3, now())
		ON CONFLICT (driver_id, job_id) DO UPDATE
		SET zone_ids = EXCLUDED.zone_ids, updated_at = now()
	`, driverID, jobID, zoneIDs)
	if err != nil {
		return fmt.Errorf("upsert zone state: %w", err)
	}
	return nil
}

// diffZones returns (entered, exited) lists. entered are zones in
// `current` not in `prev`; exited are zones in `prev` not in
// `current`. Compares by ID — labels are looked up from current/prev
// by the caller as needed.
func diffZones(current []Zone, prev []uuid.UUID) (entered []Zone, exitedIDs []uuid.UUID) {
	prevSet := make(map[uuid.UUID]struct{}, len(prev))
	for _, id := range prev {
		prevSet[id] = struct{}{}
	}
	currentSet := make(map[uuid.UUID]struct{}, len(current))
	for _, z := range current {
		currentSet[z.ID] = struct{}{}
		if _, ok := prevSet[z.ID]; !ok {
			entered = append(entered, z)
		}
	}
	for _, id := range prev {
		if _, ok := currentSet[id]; !ok {
			exitedIDs = append(exitedIDs, id)
		}
	}
	return entered, exitedIDs
}

// zoneIDs is a tiny helper for the upsert call.
func zoneIDs(zs []Zone) []uuid.UUID {
	out := make([]uuid.UUID, 0, len(zs))
	for _, z := range zs {
		out = append(out, z.ID)
	}
	return out
}

// sameZoneSet avoids a pointless UPSERT when nothing changed.
func sameZoneSet(zs []Zone, ids []uuid.UUID) bool {
	if len(zs) != len(ids) {
		return false
	}
	seen := make(map[uuid.UUID]struct{}, len(ids))
	for _, id := range ids {
		seen[id] = struct{}{}
	}
	for _, z := range zs {
		if _, ok := seen[z.ID]; !ok {
			return false
		}
	}
	return true
}
