package jobs

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// DetentionRates says when waiting on site becomes chargeable and what it
// suggests charging.
type DetentionRates struct {
	FreeMinutes        int
	CustomerCentsPerHr int64
	DriverCentsPerHr   int64
}

// Detention is a job's waiting time and the charges it suggests. No amount is
// ever set from it. OnSiteMinutes, BillableMinutes and CustomerCents cover
// every driver who waited; the two driver fields only the job's current driver,
// who is the one paid for completing it.
type Detention struct {
	JobID                 uuid.UUID `json:"job_id"`
	OnSiteMinutes         int       `json:"on_site_minutes"`
	FreeMinutes           int       `json:"free_minutes"`
	BillableMinutes       int       `json:"billable_minutes"`
	CustomerCents         int64     `json:"customer_cents"`
	DriverBillableMinutes int       `json:"driver_billable_minutes"`
	DriverCents           int64     `json:"driver_cents"`
	Running               bool      `json:"running"`
}

// WithDetention sets the waiting-time allowance and rates.
func (s *Service) WithDetention(r DetentionRates) *Service {
	s.detention = r
	return s
}

// visit is one stay on site; end is zero while it lasts.
type visit struct {
	driver     uuid.UUID
	start, end time.Time
}

// billable adds up the stays. Minutes round up and the free allowance comes off.
func (r DetentionRates) billable(visits []visit, now time.Time) (onSite, billable int, running bool) {
	var total time.Duration
	for _, v := range visits {
		end := v.end
		if end.IsZero() {
			end, running = now, true
		}
		total += max(0, end.Sub(v.start))
	}
	onSite = int((total + time.Minute - 1) / time.Minute)
	return onSite, max(0, onSite-r.FreeMinutes), running
}

// charge turns stays on site into a suggestion. The customer's covers every
// stay; the driver's only those of driver, with the free allowance applied to
// their own waiting. Cents round half up.
func (r DetentionRates) charge(visits []visit, driver uuid.UUID, now time.Time) Detention {
	d := Detention{FreeMinutes: r.FreeMinutes}
	d.OnSiteMinutes, d.BillableMinutes, d.Running = r.billable(visits, now)
	var own []visit
	for _, v := range visits {
		if v.driver == driver {
			own = append(own, v)
		}
	}
	_, d.DriverBillableMinutes, _ = r.billable(own, now)
	d.CustomerCents = (int64(d.BillableMinutes)*r.CustomerCentsPerHr + 30) / 60
	d.DriverCents = (int64(d.DriverBillableMinutes)*r.DriverCentsPerHr + 30) / 60
	return d
}

type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// visits reads a job's stays on site from its timeline.
func visits(ctx context.Context, db querier, jobID uuid.UUID) ([]visit, error) {
	rows, err := db.Query(ctx, `
		SELECT from_status, to_status, driver_id, at FROM job_events
		WHERE job_id = $1 AND (from_status = 'on_site' OR to_status = 'on_site') ORDER BY id
	`, jobID)
	if err != nil {
		return nil, fmt.Errorf("job visits: %w", err)
	}
	defer rows.Close()
	var out []visit
	for rows.Next() {
		var from, to Status
		var driver *uuid.UUID
		var at time.Time
		if err := rows.Scan(&from, &to, &driver, &at); err != nil {
			return nil, fmt.Errorf("scan visit: %w", err)
		}
		switch {
		case to == StatusOnSite:
			v := visit{start: at}
			if driver != nil {
				v.driver = *driver
			}
			out = append(out, v)
		case len(out) > 0 && out[len(out)-1].end.IsZero():
			out[len(out)-1].end = at
		}
	}
	return out, rows.Err()
}

func (s *Service) detentionOn(ctx context.Context, db querier, jobID uuid.UUID) (Detention, error) {
	// The database's clock measures an unfinished stay.
	var now time.Time
	var driver *uuid.UUID
	if err := db.QueryRow(ctx, `SELECT clock_timestamp(), driver_id FROM jobs WHERE id = $1`, jobID).
		Scan(&now, &driver); err != nil {
		return Detention{}, fmt.Errorf("read job driver: %w", err)
	}
	vs, err := visits(ctx, db, jobID)
	if err != nil {
		return Detention{}, err
	}
	var current uuid.UUID
	if driver != nil {
		current = *driver
	}
	d := s.detention.charge(vs, current, now)
	d.JobID = jobID
	return d, nil
}

func (s *Service) detentionTx(ctx context.Context, tx pgx.Tx, jobID uuid.UUID) (Detention, error) {
	return s.detentionOn(ctx, tx, jobID)
}

// Detention is the job's waiting time so far.
func (s *Service) Detention(ctx context.Context, jobID uuid.UUID) (Detention, error) {
	return s.detentionOn(ctx, s.pool, jobID)
}
