package invoice

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// EnrichedInvoice carries every field the rich PDF needs. Built by joining
// jobs / customers / drivers / tickets out of the shared Postgres database
// at render time, so an old draft invoice still reflects the canonical job
// state instead of a stale snapshot.
type EnrichedInvoice struct {
	Invoice  Invoice
	Job      *JobView
	Customer *PartyView
	Driver   *PartyView
	Ticket   *TicketView
}

type JobView struct {
	ID          string
	Status      string
	Pickup      string
	PickupLat   *float64
	PickupLng   *float64
	Dropoff     string
	DropoffLat  *float64
	DropoffLng  *float64
	ScheduledAt *time.Time
	CreatedAt   *time.Time
	UpdatedAt   *time.Time
}

type PartyView struct {
	ID   string
	Name string
}

type TicketView struct {
	ID                   string
	Status               string
	Notes                string
	PhotoKeys            []string
	RouteDistanceMeters  *float64
	RouteDurationSeconds *float64
	CreatedAt            *time.Time
	CompletedAt          *time.Time
}

// Distance helpers — keep formatting consistent across the PDF.
func (t *TicketView) DistanceMiles() (float64, bool) {
	if t == nil || t.RouteDistanceMeters == nil {
		return 0, false
	}
	return *t.RouteDistanceMeters / 1609.344, true
}

func (t *TicketView) DurationLabel() (string, bool) {
	if t == nil || t.RouteDurationSeconds == nil {
		return "", false
	}
	total := int(*t.RouteDurationSeconds + 0.5)
	h := total / 3600
	m := (total % 3600) / 60
	switch {
	case h > 0 && m > 0:
		return formatHM(h, m), true
	case h > 0:
		return formatH(h), true
	default:
		return formatM(m), true
	}
}

func formatHM(h, m int) string { return itoa(h) + "h " + itoa(m) + "m" }
func formatH(h int) string     { return itoa(h) + "h" }
func formatM(m int) string     { return itoa(m) + "m" }

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	buf := make([]byte, 0, 8)
	for n > 0 {
		buf = append([]byte{byte('0' + n%10)}, buf...)
		n /= 10
	}
	if neg {
		buf = append([]byte{'-'}, buf...)
	}
	return string(buf)
}

// Enricher reads from the shared Postgres database. All services run against
// one database and one schema, so it can SELECT across service-owned tables.
type Enricher struct {
	pool *pgxpool.Pool
}

func NewEnricher(pool *pgxpool.Pool) *Enricher {
	return &Enricher{pool: pool}
}

func (e *Enricher) Enrich(ctx context.Context, inv Invoice) (EnrichedInvoice, error) {
	out := EnrichedInvoice{Invoice: inv}

	if inv.JobID != nil {
		job, err := e.fetchJob(ctx, *inv.JobID)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return out, err
		}
		if err == nil {
			out.Job = &job
		}
	}

	// Customer lookup — prefer the invoice's customer_id, fall back to job.
	custID := ""
	if inv.CustomerID != nil {
		custID = *inv.CustomerID
	}
	if custID != "" {
		party, err := e.fetchParty(ctx, "customers", custID)
		if err == nil {
			out.Customer = &party
		}
	}

	// Driver lookup — only when the job has been assigned.
	if out.Job != nil {
		driverID, err := e.fetchJobDriver(ctx, out.Job.ID)
		if err == nil && driverID != "" {
			party, perr := e.fetchParty(ctx, "drivers", driverID)
			if perr == nil {
				out.Driver = &party
			}
		}
	}

	if inv.JobID != nil {
		ticket, err := e.fetchTicket(ctx, *inv.JobID)
		if err == nil {
			out.Ticket = &ticket
		}
	}

	return out, nil
}

func (e *Enricher) fetchJob(ctx context.Context, jobID string) (JobView, error) {
	id, err := uuid.Parse(jobID)
	if err != nil {
		return JobView{}, err
	}
	var (
		v                       JobView
		sched, created, updated *time.Time
	)
	const q = `
		SELECT id::text, status,
		       pickup, pickup_lat, pickup_lng,
		       dropoff, dropoff_lat, dropoff_lng,
		       scheduled_at, created_at, updated_at
		  FROM jobs WHERE id = $1`
	err = e.pool.QueryRow(ctx, q, id).Scan(
		&v.ID, &v.Status,
		&v.Pickup, &v.PickupLat, &v.PickupLng,
		&v.Dropoff, &v.DropoffLat, &v.DropoffLng,
		&sched, &created, &updated,
	)
	if err != nil {
		return JobView{}, err
	}
	v.ScheduledAt = sched
	v.CreatedAt = created
	v.UpdatedAt = updated
	return v, nil
}

func (e *Enricher) fetchJobDriver(ctx context.Context, jobID string) (string, error) {
	id, err := uuid.Parse(jobID)
	if err != nil {
		return "", err
	}
	var driverID *string
	err = e.pool.QueryRow(ctx,
		`SELECT driver_id::text FROM jobs WHERE id = $1`, id).Scan(&driverID)
	if err != nil {
		return "", err
	}
	if driverID == nil {
		return "", nil
	}
	return *driverID, nil
}

func (e *Enricher) fetchParty(ctx context.Context, table, id string) (PartyView, error) {
	uid, err := uuid.Parse(id)
	if err != nil {
		return PartyView{}, err
	}
	var p PartyView
	// `customers` and `drivers` are constant identifiers; safe to interpolate.
	err = e.pool.QueryRow(ctx,
		`SELECT id::text, name FROM `+table+` WHERE id = $1`, uid).Scan(&p.ID, &p.Name)
	return p, err
}

func (e *Enricher) fetchTicket(ctx context.Context, jobID string) (TicketView, error) {
	id, err := uuid.Parse(jobID)
	if err != nil {
		return TicketView{}, err
	}
	var (
		v       TicketView
		photos  []string
		created *time.Time
		done    *time.Time
	)
	const q = `
		SELECT id::text, status, COALESCE(notes,''), COALESCE(photo_keys, '{}'),
		       route_distance_meters, route_duration_seconds,
		       created_at, completed_at
		  FROM tickets WHERE job_id = $1`
	err = e.pool.QueryRow(ctx, q, id).Scan(
		&v.ID, &v.Status, &v.Notes, &photos,
		&v.RouteDistanceMeters, &v.RouteDurationSeconds,
		&created, &done,
	)
	if err != nil {
		return TicketView{}, err
	}
	v.PhotoKeys = photos
	v.CreatedAt = created
	v.CompletedAt = done
	return v, nil
}
