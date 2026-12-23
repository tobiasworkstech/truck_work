// Package incidents owns the problems drivers report from the road. Reporting
// one never changes the job's status.
package incidents

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/tobiasworkstech/truck_work/pkg/audit"
	"github.com/tobiasworkstech/truck_work/pkg/cursor"
	"github.com/tobiasworkstech/truck_work/pkg/objstore"
)

const (
	StatusOpen     = "open"
	StatusResolved = "resolved"
	maxNote        = 500
)

var (
	ErrNotFound = errors.New("incident not found")
	ErrNoStore  = errors.New("object storage not configured")
)

// invalidReport says what is wrong with a report, or "".
func invalidReport(kind, note string) string {
	switch kind {
	case "delay", "breakdown", "site_closed", "load_refused":
	case "other":
		if note == "" {
			return "note required for kind other"
		}
	default:
		return "kind must be delay, breakdown, site_closed, load_refused or other"
	}
	if utf8.RuneCountInString(note) > maxNote {
		return "note must be at most 500 characters"
	}
	return ""
}

type Incident struct {
	ID           uuid.UUID  `json:"id"`
	JobID        uuid.UUID  `json:"job_id"`
	DriverID     *uuid.UUID `json:"driver_id"`
	Kind         string     `json:"kind"`
	Note         string     `json:"note"`
	HasPhoto     bool       `json:"has_photo"`
	Status       string     `json:"status"`
	CreatedAt    time.Time  `json:"created_at"`
	ResolvedAt   *time.Time `json:"resolved_at"`
	ResolvedNote string     `json:"resolved_note"`
	PhotoKey     string     `json:"-"`
}

type NewIncident struct {
	JobID      uuid.UUID
	DriverID   *uuid.UUID
	Kind, Note string
	PhotoKey   string
	ReportedBy string
	Key        uuid.UUID // Idempotency-Key, Nil if none
}

type ListFilter struct {
	Status string
	Limit  int
	Cursor cursor.Cursor
}

type Page struct {
	Incidents []Incident
	Next      cursor.Cursor
}

type Repo struct{ pool *pgxpool.Pool }

func NewRepo(pool *pgxpool.Pool) *Repo { return &Repo{pool: pool} }

const columns = `id, job_id, driver_id, kind, note, photo_key IS NOT NULL, status,
	created_at, resolved_at, resolved_note, COALESCE(photo_key, '')`

func scan(s interface{ Scan(...any) error }, i *Incident) error {
	return s.Scan(&i.ID, &i.JobID, &i.DriverID, &i.Kind, &i.Note, &i.HasPhoto, &i.Status,
		&i.CreatedAt, &i.ResolvedAt, &i.ResolvedNote, &i.PhotoKey)
}

// querier is the pool, or the transaction of a caller that has one open and so
// must not take a second connection.
type querier interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

func one(ctx context.Context, db querier, where string, args ...any) (Incident, error) {
	var i Incident
	err := scan(db.QueryRow(ctx, `SELECT `+columns+` FROM job_incidents `+where, args...), &i)
	if errors.Is(err, pgx.ErrNoRows) {
		return Incident{}, ErrNotFound
	}
	if err != nil {
		return Incident{}, fmt.Errorf("select incident: %w", err)
	}
	return i, nil
}

func (r *Repo) Get(ctx context.Context, id uuid.UUID) (Incident, error) {
	return get(ctx, r.pool, id)
}

func get(ctx context.Context, db querier, id uuid.UUID) (Incident, error) {
	return one(ctx, db, `WHERE id = $1`, id)
}

// ByKey returns the report a reporter already sent under this key.
func (r *Repo) ByKey(ctx context.Context, jobID uuid.UUID, reporter string, key uuid.UUID) (Incident, error) {
	return byKey(ctx, r.pool, jobID, reporter, key)
}

func byKey(ctx context.Context, db querier, jobID uuid.UUID, reporter string, key uuid.UUID) (Incident, error) {
	return one(ctx, db, `WHERE job_id = $1 AND reported_by = $2 AND idempotency_key = $3`, jobID, reporter, key)
}

// Insert adds a report. created is false when the key was already used.
func (r *Repo) Insert(ctx context.Context, tx pgx.Tx, in NewIncident) (Incident, bool, error) {
	var key *uuid.UUID
	if in.Key != uuid.Nil {
		key = &in.Key
	}
	var i Incident
	err := scan(tx.QueryRow(ctx, `
		INSERT INTO job_incidents (id, job_id, driver_id, kind, note, photo_key, reported_by, idempotency_key)
		VALUES ($1, $2, $3, $4, $5, NULLIF($6, ''), $7, $8)
		ON CONFLICT (job_id, reported_by, idempotency_key) DO NOTHING
		RETURNING `+columns,
		uuid.New(), in.JobID, in.DriverID, in.Kind, in.Note, in.PhotoKey, in.ReportedBy, key), &i)
	if errors.Is(err, pgx.ErrNoRows) {
		return Incident{}, false, nil
	}
	if err != nil {
		return Incident{}, false, fmt.Errorf("insert incident: %w", err)
	}
	return i, true, nil
}

// ForJob lists a job's reports, oldest first.
func (r *Repo) ForJob(ctx context.Context, jobID uuid.UUID) ([]Incident, error) {
	rows, err := r.pool.Query(ctx, `SELECT `+columns+` FROM job_incidents WHERE job_id = $1 ORDER BY created_at, id`, jobID)
	if err != nil {
		return nil, fmt.Errorf("job incidents: %w", err)
	}
	return collect(rows)
}

func collect(rows pgx.Rows) ([]Incident, error) {
	defer rows.Close()
	out := []Incident{}
	for rows.Next() {
		var i Incident
		if err := scan(rows, &i); err != nil {
			return nil, fmt.Errorf("scan incident: %w", err)
		}
		out = append(out, i)
	}
	return out, rows.Err()
}

// List pages through every job's reports, newest first.
func (r *Repo) List(ctx context.Context, f ListFilter) (Page, error) {
	limit := f.Limit
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	var at, id any
	if !f.Cursor.Empty() {
		at, id = f.Cursor.Time, f.Cursor.ID
	}
	rows, err := r.pool.Query(ctx, `
		SELECT `+columns+` FROM job_incidents
		WHERE ($1 = '' OR status = $1)
		  AND ($2::timestamptz IS NULL
		       OR created_at < $2::timestamptz
		       OR (created_at = $2::timestamptz AND id < $3::uuid))
		ORDER BY created_at DESC, id DESC
		LIMIT $4
	`, f.Status, at, id, limit+1)
	if err != nil {
		return Page{}, fmt.Errorf("list incidents: %w", err)
	}
	out, err := collect(rows)
	if err != nil {
		return Page{}, err
	}
	var next cursor.Cursor
	if len(out) > limit {
		last := out[limit-1]
		out = out[:limit]
		next = cursor.FromRow(last.CreatedAt, last.ID)
	}
	return Page{Incidents: out, Next: next}, nil
}

type Service struct {
	repo  *Repo
	pool  *pgxpool.Pool
	audit *audit.Recorder
	obj   *objstore.Client // nil = photos unavailable
}

func NewService(repo *Repo, pool *pgxpool.Pool, rec *audit.Recorder, obj *objstore.Client) *Service {
	return &Service{repo: repo, pool: pool, audit: rec, obj: obj}
}

// PutPhoto stores a report's photo and returns its key.
func (s *Service) PutPhoto(ctx context.Context, jobID uuid.UUID, body io.Reader, size int64, mime, ext string) (string, error) {
	if s.obj == nil {
		return "", ErrNoStore
	}
	key := fmt.Sprintf("incidents/%s/%s%s", jobID, uuid.New(), ext)
	return key, s.obj.Put(ctx, key, body, size, mime)
}

// Report records a problem. A repeat under the same key returns the first
// report with created false, and drops the photo uploaded for the repeat.
func (s *Service) Report(ctx context.Context, in NewIncident) (Incident, bool, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Incident{}, false, fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	i, created, err := s.repo.Insert(ctx, tx, in)
	if err != nil {
		return Incident{}, false, err
	}
	if !created {
		// Under READ COMMITTED this statement sees the row that won.
		i, err = byKey(ctx, tx, in.JobID, in.ReportedBy, in.Key)
		// Nothing was written: free the connection before the storage call.
		_ = tx.Rollback(ctx)
		if in.PhotoKey != "" && s.obj != nil {
			_ = s.obj.Delete(ctx, in.PhotoKey)
		}
		return i, false, err
	}
	if err := s.audit.WriteTx(ctx, tx, audit.Entry{
		Action: "incident.report", Resource: "incident", ResourceID: i.ID, After: i,
	}); err != nil {
		return Incident{}, false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Incident{}, false, fmt.Errorf("commit: %w", err)
	}
	return i, true, nil
}

func (s *Service) ByKey(ctx context.Context, jobID uuid.UUID, reporter string, key uuid.UUID) (Incident, error) {
	return s.repo.ByKey(ctx, jobID, reporter, key)
}

func (s *Service) Get(ctx context.Context, id uuid.UUID) (Incident, error) {
	return s.repo.Get(ctx, id)
}

func (s *Service) ForJob(ctx context.Context, jobID uuid.UUID) ([]Incident, error) {
	return s.repo.ForJob(ctx, jobID)
}

func (s *Service) List(ctx context.Context, f ListFilter) (Page, error) {
	return s.repo.List(ctx, f)
}

// Resolve closes a report. Resolving a resolved one changes nothing.
func (s *Service) Resolve(ctx context.Context, id uuid.UUID, note, by string) (Incident, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Incident{}, fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var i Incident
	err = scan(tx.QueryRow(ctx, `
		UPDATE job_incidents SET status = 'resolved', resolved_at = now(), resolved_note = $2, resolved_by = $3
		WHERE id = $1 AND status = 'open' RETURNING `+columns, id, note, by), &i)
	if errors.Is(err, pgx.ErrNoRows) {
		return get(ctx, tx, id)
	}
	if err != nil {
		return Incident{}, fmt.Errorf("resolve incident: %w", err)
	}
	if err := s.audit.WriteTx(ctx, tx, audit.Entry{
		Action: "incident.resolve", Resource: "incident", ResourceID: id, After: i,
	}); err != nil {
		return Incident{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Incident{}, fmt.Errorf("commit: %w", err)
	}
	return i, nil
}

// Photo opens a report's photo.
func (s *Service) Photo(ctx context.Context, i Incident) (io.ReadCloser, string, int64, error) {
	if s.obj == nil || i.PhotoKey == "" {
		return nil, "", 0, ErrNotFound
	}
	return s.obj.Get(ctx, i.PhotoKey)
}
