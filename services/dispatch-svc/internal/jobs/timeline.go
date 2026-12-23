package jobs

import (
	"context"
	"fmt"
	"slices"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/tobiasworkstech/truck_work/pkg/auth"
)

// Why is what a caller says about a rejection or a cancellation. Both parts
// are optional.
type Why struct {
	Reason string `json:"reason"`
	Note   string `json:"note"`
}

const maxNote = 500

var (
	rejectReasons = []string{"too_far", "schedule_conflict", "vehicle_issue", "hours", "other"}
	cancelReasons = []string{"customer_request", "weather", "site_closed", "no_driver", "duplicate", "other"}
)

// invalid says what is wrong with why, or "" when it is acceptable.
func (why Why) invalid(codes []string) string {
	if why.Reason != "" && !slices.Contains(codes, why.Reason) {
		return "unknown reason"
	}
	if utf8.RuneCountInString(why.Note) > maxNote {
		return "note must be at most 500 characters"
	}
	return ""
}

const (
	roleStaff  = "staff"
	roleDriver = "driver"
	roleSystem = "system"
)

// TimelineEvent is one transition of a job.
type TimelineEvent struct {
	From      Status     `json:"from"`
	To        Status     `json:"to"`
	At        time.Time  `json:"at"`
	ActorRole string     `json:"actor_role"`
	DriverID  *uuid.UUID `json:"driver_id,omitempty"`
	Reason    string     `json:"reason,omitempty"`
	Note      string     `json:"note,omitempty"`
}

// actor names who is acting. Without claims (auth off) the caller counts as
// staff.
func actor(ctx context.Context) (sub, role string) {
	if ctx.Value(systemActor{}) != nil {
		return "", roleSystem
	}
	c, _ := auth.ClaimsFromContext(ctx)
	switch {
	case c == nil:
		return "", roleStaff
	case auth.HasRole(c, "dispatcher") || auth.HasRole(c, "admin"):
		return c.Subject, roleStaff
	case auth.HasRole(c, "driver"):
		return c.Subject, roleDriver
	}
	return c.Subject, roleStaff
}

type systemActor struct{}

// AsSystem marks work nobody asked for, such as a scheduled order.
func AsSystem(ctx context.Context) context.Context {
	return context.WithValue(ctx, systemActor{}, true)
}

// record writes a timeline row for a transition made by the caller in ctx.
func (s *Service) record(ctx context.Context, tx pgx.Tx, jobID uuid.UUID, from, to Status, driverID *uuid.UUID, why Why) (int64, error) {
	sub, role := actor(ctx)
	return s.repo.addEventTx(ctx, tx, jobID, sub, TimelineEvent{
		From: from, To: to, ActorRole: role, DriverID: driverID, Reason: why.Reason, Note: why.Note,
	})
}

func (r *Repo) addEventTx(ctx context.Context, tx pgx.Tx, jobID uuid.UUID, sub string, e TimelineEvent) (int64, error) {
	var seq int64
	err := tx.QueryRow(ctx, `
		INSERT INTO job_events (job_id, from_status, to_status, actor_sub, actor_role, driver_id, reason, note)
		VALUES ($1, $2, $3, NULLIF($4, ''), $5, $6, NULLIF($7, ''), NULLIF($8, ''))
		RETURNING id
	`, jobID, string(e.From), string(e.To), sub, e.ActorRole, e.DriverID, e.Reason, e.Note).Scan(&seq)
	if err != nil {
		return 0, fmt.Errorf("insert job event: %w", err)
	}
	return seq, nil
}

// offerLapsed reports whether an offer of the job to the driver has expired.
func (r *Repo) offerLapsed(ctx context.Context, tx pgx.Tx, jobID, driverID uuid.UUID) (bool, error) {
	var lapsed bool
	err := tx.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM job_events
		WHERE job_id = $1 AND driver_id = $2 AND reason = 'offer_expired' AND actor_role = 'system')
	`, jobID, driverID).Scan(&lapsed)
	if err != nil {
		return false, fmt.Errorf("check expired offer: %w", err)
	}
	return lapsed, nil
}

// Timeline lists a job's transitions, oldest first.
func (r *Repo) Timeline(ctx context.Context, jobID uuid.UUID) ([]TimelineEvent, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT from_status, to_status, at, actor_role, driver_id, COALESCE(reason, ''), COALESCE(note, '')
		FROM job_events WHERE job_id = $1 ORDER BY id
	`, jobID)
	if err != nil {
		return nil, fmt.Errorf("job timeline: %w", err)
	}
	defer rows.Close()
	out := []TimelineEvent{}
	for rows.Next() {
		var e TimelineEvent
		if err := rows.Scan(&e.From, &e.To, &e.At, &e.ActorRole, &e.DriverID, &e.Reason, &e.Note); err != nil {
			return nil, fmt.Errorf("scan job event: %w", err)
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func (s *Service) Timeline(ctx context.Context, jobID uuid.UUID) ([]TimelineEvent, error) {
	return s.repo.Timeline(ctx, jobID)
}

// visibleTimeline is the part of a timeline the caller may see. A customer
// sees the progress of the haul but nothing about who was offered it; a
// driver sees nothing about other drivers.
func visibleTimeline(evs []TimelineEvent, c *auth.Claims) []TimelineEvent {
	if c == nil || auth.HasRole(c, "dispatcher") || auth.HasRole(c, "admin") {
		return evs
	}
	out := []TimelineEvent{}
	for _, e := range evs {
		if !customerView(c) {
			if e.DriverID == nil || e.DriverID.String() == c.Subject {
				// Why a job was moved is the dispatcher's business.
				if e.Reason == reasonReassigned {
					e.Note = ""
				}
				out = append(out, e)
			}
			continue
		}
		switch e.To {
		case StatusPending:
			if e.From != "" { // an expired offer, not the creation
				continue
			}
		case StatusAccepted, StatusEnRoute, StatusOnSite, StatusEnRouteDropoff, StatusCompleted, StatusCancelled:
		default:
			continue
		}
		e.DriverID, e.Note = nil, ""
		if e.To != StatusCancelled {
			e.Reason = ""
		}
		out = append(out, e)
	}
	return out
}
