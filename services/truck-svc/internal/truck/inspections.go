package truck

// Vehicle inspections are a simple checklist, not a legal compliance record.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/tobiasworkstech/truck_work/pkg/cursor"
	"github.com/tobiasworkstech/truck_work/pkg/events"
)

const (
	KindPre  = "pre"
	KindPost = "post"
	maxNote  = 500
)

var ErrRetired = errors.New("truck is retired")

var itemCodes = []string{"brakes", "tires", "lights", "steering", "mirrors", "horn", "fluids",
	"load_securement", "coupling", "emergency_equipment"}

// InspectionItem is one line of the checklist. OK is a pointer so that a
// missing value is refused instead of reading as a defect.
type InspectionItem struct {
	Code string `json:"code"`
	OK   *bool  `json:"ok"`
	Note string `json:"note,omitempty"`
}

type InspectionInput struct {
	Kind   string           `json:"kind"`
	Items  []InspectionItem `json:"items"`
	Unsafe bool             `json:"unsafe"`
	Note   string           `json:"note"`
}

// normalise trims the notes and says what is wrong with the input, or "".
func (in *InspectionInput) normalise() string {
	if in.Kind != KindPre && in.Kind != KindPost {
		return "kind must be pre or post"
	}
	if len(in.Items) == 0 || len(in.Items) > len(itemCodes) {
		return "items required"
	}
	seen := map[string]bool{}
	failed := 0
	for i := range in.Items {
		it := &in.Items[i]
		it.Note = strings.TrimSpace(it.Note)
		switch {
		case !slices.Contains(itemCodes, it.Code):
			return "unknown item code"
		case seen[it.Code]:
			return "item listed twice"
		case it.OK == nil:
			return "each item needs ok"
		case utf8.RuneCountInString(it.Note) > maxNote:
			return "note must be at most 500 characters"
		case !*it.OK && it.Note == "":
			return "a failed item needs a note"
		}
		seen[it.Code] = true
		if !*it.OK {
			failed++
		}
	}
	in.Note = strings.TrimSpace(in.Note)
	if utf8.RuneCountInString(in.Note) > maxNote {
		return "note must be at most 500 characters"
	}
	if in.Unsafe && failed == 0 {
		return "unsafe needs at least one failed item"
	}
	return ""
}

func (in InspectionInput) failedCodes() []string {
	out := []string{}
	for _, it := range in.Items {
		if it.OK != nil && !*it.OK {
			out = append(out, it.Code)
		}
	}
	return out
}

type Inspection struct {
	ID        uuid.UUID        `json:"id"`
	TruckID   uuid.UUID        `json:"truck_id"`
	DriverID  *uuid.UUID       `json:"driver_id,omitempty"`
	Kind      string           `json:"kind"`
	Items     []InspectionItem `json:"items"`
	Defects   int              `json:"defects"`
	Unsafe    bool             `json:"unsafe"`
	Note      string           `json:"note,omitempty"`
	CreatedAt time.Time        `json:"created_at"`
}

// Submission is who is sending an inspection.
type Submission struct {
	TruckID uuid.UUID
	// DriverID is nil for staff. A driver must have the truck.
	DriverID *uuid.UUID
	By       string
	Key      uuid.UUID // Idempotency-Key, Nil if none
}

const inspectionCols = `id, truck_id, driver_id, kind, items, defects, unsafe, note, created_at`

func scanInspection(row pgx.Row) (Inspection, error) {
	var i Inspection
	var items []byte
	if err := row.Scan(&i.ID, &i.TruckID, &i.DriverID, &i.Kind, &items, &i.Defects, &i.Unsafe, &i.Note, &i.CreatedAt); err != nil {
		return Inspection{}, err
	}
	if err := json.Unmarshal(items, &i.Items); err != nil {
		return Inspection{}, fmt.Errorf("decode items: %w", err)
	}
	return i, nil
}

// Mine lists the trucks assigned to a driver.
func (r *Repo) Mine(ctx context.Context, driverID uuid.UUID) ([]Item, error) {
	rows, err := r.pool.Query(ctx, `SELECT id, name, type, status, location, driver_id, created_at, updated_at
		FROM trucks WHERE driver_id = $1 ORDER BY name, id`, driverID)
	if err != nil {
		return nil, fmt.Errorf("list driver trucks: %w", err)
	}
	defer rows.Close()
	items := []Item{}
	for rows.Next() {
		var it Item
		if err := rows.Scan(&it.ID, &it.Name, &it.Type, &it.Status, &it.Location, &it.DriverID, &it.CreatedAt, &it.UpdatedAt); err != nil {
			return nil, err
		}
		items = append(items, it)
	}
	return items, rows.Err()
}

// inspectionByKey reads an earlier submission. db is the pool, or the
// transaction of a caller that has one open.
func inspectionByKey(ctx context.Context, db interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, sub Submission) (Inspection, bool, error) {
	i, err := scanInspection(db.QueryRow(ctx, `SELECT `+inspectionCols+` FROM truck_inspections
		WHERE truck_id = $1 AND submitted_by = $2 AND idempotency_key = $3`, sub.TruckID, sub.By, sub.Key))
	if errors.Is(err, pgx.ErrNoRows) {
		return Inspection{}, false, nil
	}
	if err != nil {
		return Inspection{}, false, fmt.Errorf("inspection by key: %w", err)
	}
	return i, true, nil
}

// Inspections pages a truck's inspections, newest first. by limits them to one
// submitter.
func (r *Repo) Inspections(ctx context.Context, truckID uuid.UUID, by *string, limit int, cur cursor.Cursor) ([]Inspection, cursor.Cursor, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	var at, id any
	if !cur.Empty() {
		at, id = cur.Time, cur.ID
	}
	rows, err := r.pool.Query(ctx, `SELECT `+inspectionCols+` FROM truck_inspections
		WHERE truck_id = $1 AND ($2::text IS NULL OR submitted_by = $2)
		  AND ($3::timestamptz IS NULL OR created_at < $3::timestamptz
		       OR (created_at = $3::timestamptz AND id < $4::uuid))
		ORDER BY created_at DESC, id DESC LIMIT $5`, truckID, by, at, id, limit+1)
	if err != nil {
		return nil, cursor.Cursor{}, fmt.Errorf("list inspections: %w", err)
	}
	defer rows.Close()
	out := []Inspection{}
	for rows.Next() {
		i, err := scanInspection(rows)
		if err != nil {
			return nil, cursor.Cursor{}, err
		}
		out = append(out, i)
	}
	if err := rows.Err(); err != nil {
		return nil, cursor.Cursor{}, err
	}
	var next cursor.Cursor
	if len(out) > limit {
		last := out[limit-1]
		out = out[:limit]
		next = cursor.FromRow(last.CreatedAt, last.ID)
	}
	return out, next, nil
}

// Mine lists the trucks assigned to a driver.
func (s *Service) Mine(ctx context.Context, driverID uuid.UUID) ([]Item, error) {
	return s.repo.Mine(ctx, driverID)
}

func (s *Service) Inspections(ctx context.Context, truckID uuid.UUID, by *string, limit int, cur cursor.Cursor) ([]Inspection, cursor.Cursor, error) {
	return s.repo.Inspections(ctx, truckID, by, limit, cur)
}

// Inspect records an inspection. An unsafe one puts the truck in maintenance
// and announces it, in the same transaction. created is false for a repeat of
// an earlier submission.
func (s *Service) Inspect(ctx context.Context, sub Submission, in InspectionInput) (Inspection, bool, error) {
	if sub.Key != uuid.Nil {
		if old, ok, err := inspectionByKey(ctx, s.repo.pool, sub); err != nil || ok {
			return old, false, err
		}
	}
	tx, err := s.repo.pool.Begin(ctx)
	if err != nil {
		return Inspection{}, false, fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var name, status string
	var driver *uuid.UUID
	err = tx.QueryRow(ctx, `SELECT name, status, driver_id FROM trucks WHERE id = $1 FOR UPDATE`, sub.TruckID).
		Scan(&name, &status, &driver)
	if errors.Is(err, pgx.ErrNoRows) {
		return Inspection{}, false, ErrNotFound
	}
	if err != nil {
		return Inspection{}, false, fmt.Errorf("lock truck: %w", err)
	}
	if sub.DriverID != nil && (driver == nil || *driver != *sub.DriverID) {
		return Inspection{}, false, ErrNotFound
	}
	if status == StatusRetired {
		return Inspection{}, false, ErrRetired
	}

	items, err := json.Marshal(in.Items)
	if err != nil {
		return Inspection{}, false, fmt.Errorf("encode items: %w", err)
	}
	var key *uuid.UUID
	if sub.Key != uuid.Nil {
		key = &sub.Key
	}
	codes := in.failedCodes()
	i, err := scanInspection(tx.QueryRow(ctx, `
		INSERT INTO truck_inspections (id, truck_id, driver_id, kind, items, defects, unsafe, note, submitted_by, idempotency_key)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
		ON CONFLICT (truck_id, submitted_by, idempotency_key) DO NOTHING
		RETURNING `+inspectionCols,
		uuid.New(), sub.TruckID, sub.DriverID, in.Kind, items, len(codes), in.Unsafe, in.Note, sub.By, key))
	if errors.Is(err, pgx.ErrNoRows) {
		// The truck lock made the other send commit first.
		old, _, err := inspectionByKey(ctx, tx, sub)
		return old, false, err
	}
	if err != nil {
		return Inspection{}, false, fmt.Errorf("insert inspection: %w", err)
	}
	if in.Unsafe {
		if status != StatusMaintenance {
			if _, err := tx.Exec(ctx, `UPDATE trucks SET status = 'maintenance', updated_at = now() WHERE id = $1`, sub.TruckID); err != nil {
				return Inspection{}, false, fmt.Errorf("set maintenance: %w", err)
			}
		}
		ev := events.TruckDefectReported{
			InspectionID: i.ID.String(), TruckID: sub.TruckID.String(), TruckName: name,
			FailedCodes: codes, At: i.CreatedAt,
		}
		if sub.DriverID != nil {
			ev.DriverID = sub.DriverID.String()
		}
		if err := s.pub.PublishWithTx(ctx, tx, events.SubjectTruckDefectReported, ev); err != nil {
			return Inspection{}, false, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return Inspection{}, false, fmt.Errorf("commit: %w", err)
	}
	return i, true, nil
}
