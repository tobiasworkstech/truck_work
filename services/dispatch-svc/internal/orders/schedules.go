package orders

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/tobiasworkstech/truck_work/pkg/audit"
	"github.com/tobiasworkstech/truck_work/services/dispatch-svc/internal/jobs"
)

const (
	dateLayout = "2006-01-02"
	// An order is created this long before it is due.
	lead = 24 * time.Hour
	// A run missed by less than this, after a restart, is still created.
	catchUp = time.Hour
)

var ErrScheduleNotFound = errors.New("order schedule not found")

// Schedule repeats an order on some weekdays at a local time.
type Schedule struct {
	ID        uuid.UUID `json:"id"`
	Template  Haul      `json:"template"`
	Weekdays  []int     `json:"weekdays"` // 1 = Monday .. 7 = Sunday
	LocalTime string    `json:"local_time"`
	Timezone  string    `json:"timezone"`
	StartDate string    `json:"start_date"`
	EndDate   string    `json:"end_date,omitempty"`
	Active    bool      `json:"active"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// invalid says what is wrong with a new schedule, or "".
func (s *Schedule) invalid() string {
	if msg := s.Template.invalid(); msg != "" {
		return msg
	}
	if len(s.Weekdays) == 0 {
		return "weekdays required"
	}
	slices.Sort(s.Weekdays)
	s.Weekdays = slices.Compact(s.Weekdays)
	if s.Weekdays[0] < 1 || s.Weekdays[len(s.Weekdays)-1] > 7 {
		return "weekdays must be 1 (Monday) to 7 (Sunday)"
	}
	if t, err := time.Parse("15:04", s.LocalTime); err != nil || t.Format("15:04") != s.LocalTime {
		return "local_time must be HH:MM"
	}
	// "" and "Local" load, but mean the server's zone.
	if s.Timezone == "" || s.Timezone == "Local" {
		return "timezone required"
	}
	if _, err := time.LoadLocation(s.Timezone); err != nil {
		return "unknown timezone"
	}
	start, err := time.Parse(dateLayout, s.StartDate)
	if err != nil {
		return "start_date must be YYYY-MM-DD"
	}
	if s.EndDate != "" {
		end, err := time.Parse(dateLayout, s.EndDate)
		if err != nil || end.Before(start) {
			return "end_date must be YYYY-MM-DD, not before start_date"
		}
	}
	return ""
}

// localInstant is the moment a wall clock in loc reads hour:minute on day.
// A time the clock skips is moved past the gap; a time it reads twice is taken
// once.
func localInstant(day time.Time, hour, minute int, loc *time.Location) time.Time {
	y, m, d := day.Date()
	t := time.Date(y, m, d, hour, minute, 0, 0, loc)
	if t.Hour() == hour && t.Minute() == minute {
		return t
	}
	// Skipped: read it with the offset in force before the change.
	_, before := t.Add(-12 * time.Hour).Zone()
	return time.Date(y, m, d, hour, minute, 0, 0, time.UTC).Add(-time.Duration(before) * time.Second).In(loc)
}

type run struct {
	date time.Time // calendar date in the schedule's zone, as UTC midnight
	at   time.Time
}

// dueRuns lists the runs whose order should exist at now: those due within the
// next day, and any just missed, but none from before the schedule was made.
func dueRuns(s Schedule, now time.Time) ([]run, error) {
	loc, err := time.LoadLocation(s.Timezone)
	if err != nil {
		return nil, fmt.Errorf("schedule %s: %w", s.ID, err)
	}
	clock, err := time.Parse("15:04", s.LocalTime)
	if err != nil {
		return nil, fmt.Errorf("schedule %s: %w", s.ID, err)
	}
	y, m, d := now.In(loc).Date()
	today := time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
	var out []run
	// Yesterday covers a run just missed before midnight; two days ahead
	// covers a 23-hour day.
	for offset := -1; offset <= 2; offset++ {
		date := today.AddDate(0, 0, offset)
		weekday := (int(date.Weekday())+6)%7 + 1
		iso := date.Format(dateLayout)
		if !slices.Contains(s.Weekdays, weekday) || iso < s.StartDate || (s.EndDate != "" && iso > s.EndDate) {
			continue
		}
		at := localInstant(date, clock.Hour(), clock.Minute(), loc)
		if at.After(now.Add(lead)) || at.Before(now.Add(-catchUp)) || at.Before(s.CreatedAt) {
			continue
		}
		out = append(out, run{date: date, at: at.UTC()})
	}
	return out, nil
}

const scheduleColumns = `id, template, weekdays, local_time, timezone,
	to_char(start_date, 'YYYY-MM-DD'), COALESCE(to_char(end_date, 'YYYY-MM-DD'), ''),
	active, created_at, updated_at`

func scanSchedule(s interface{ Scan(...any) error }, sc *Schedule) error {
	var template []byte
	var days []int32
	if err := s.Scan(&sc.ID, &template, &days, &sc.LocalTime, &sc.Timezone,
		&sc.StartDate, &sc.EndDate, &sc.Active, &sc.CreatedAt, &sc.UpdatedAt); err != nil {
		return err
	}
	sc.Weekdays = make([]int, len(days))
	for i, d := range days {
		sc.Weekdays[i] = int(d)
	}
	return json.Unmarshal(template, &sc.Template)
}

func (r *Repo) querySchedules(ctx context.Context, where string, args ...any) ([]Schedule, error) {
	rows, err := r.pool.Query(ctx, `SELECT `+scheduleColumns+` FROM order_schedules `+where, args...)
	if err != nil {
		return nil, fmt.Errorf("list schedules: %w", err)
	}
	defer rows.Close()
	out := []Schedule{}
	for rows.Next() {
		var sc Schedule
		if err := scanSchedule(rows, &sc); err != nil {
			return nil, fmt.Errorf("scan schedule: %w", err)
		}
		out = append(out, sc)
	}
	return out, rows.Err()
}

func (s *Service) CreateSchedule(ctx context.Context, in Schedule) (Schedule, error) {
	template, err := json.Marshal(in.Template)
	if err != nil {
		return Schedule{}, fmt.Errorf("marshal template: %w", err)
	}
	var out Schedule
	err = s.withTx(ctx, func(tx pgx.Tx) error {
		err := scanSchedule(tx.QueryRow(ctx, `
			INSERT INTO order_schedules (id, customer_id, template, weekdays, local_time, timezone, start_date, end_date)
			VALUES ($1, $2, $3, $4, $5, $6, $7::date, NULLIF($8, '')::date)
			RETURNING `+scheduleColumns,
			uuid.New(), in.Template.CustomerID, template, in.Weekdays, in.LocalTime, in.Timezone,
			in.StartDate, in.EndDate), &out)
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23503" {
			return ErrUnknownCustomer
		}
		if err != nil {
			return fmt.Errorf("insert schedule: %w", err)
		}
		return s.audit.WriteTx(ctx, tx, audit.Entry{
			Action: "order_schedule.create", Resource: "order_schedule", ResourceID: out.ID, After: out,
		})
	})
	if err != nil {
		return Schedule{}, err
	}
	return out, nil
}

func (s *Service) ListSchedules(ctx context.Context) ([]Schedule, error) {
	return s.repo.querySchedules(ctx, `ORDER BY created_at DESC, id DESC`)
}

// SetActive pauses or resumes a schedule. Orders already created stay.
func (s *Service) SetActive(ctx context.Context, id uuid.UUID, active bool) (Schedule, error) {
	var out Schedule
	err := s.withTx(ctx, func(tx pgx.Tx) error {
		err := scanSchedule(tx.QueryRow(ctx, `
			UPDATE order_schedules SET active = $2,
				updated_at = CASE WHEN active <> $2 THEN now() ELSE updated_at END
			WHERE id = $1 RETURNING `+scheduleColumns, id, active), &out)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrScheduleNotFound
		}
		if err != nil {
			return fmt.Errorf("set schedule active: %w", err)
		}
		return s.audit.WriteTx(ctx, tx, audit.Entry{
			Action: "order_schedule.set_active", Resource: "order_schedule", ResourceID: id, After: out,
		})
	})
	if err != nil {
		return Schedule{}, err
	}
	return out, nil
}

// RunSchedules creates the orders that are due and reports how many. Restarts
// and replicas are safe: a schedule has one order per day.
func (s *Service) RunSchedules(ctx context.Context, now time.Time) (int, error) {
	active, err := s.repo.querySchedules(ctx, `WHERE active ORDER BY created_at`)
	if err != nil {
		return 0, err
	}
	ctx = jobs.AsSystem(ctx)
	total := 0
	var errs []error
	for _, sc := range active {
		runs, err := dueRuns(sc, now)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		for _, r := range runs {
			made := false
			err := s.withTx(ctx, func(tx pgx.Tx) error {
				// Holding the row makes a pause wait, or win.
				var on bool
				if err := tx.QueryRow(ctx,
					`SELECT active FROM order_schedules WHERE id = $1 FOR SHARE`, sc.ID).Scan(&on); err != nil {
					return fmt.Errorf("lock schedule: %w", err)
				}
				if !on {
					return nil
				}
				var exists bool
				if err := tx.QueryRow(ctx,
					`SELECT EXISTS (SELECT 1 FROM orders WHERE schedule_id = $1 AND run_date = $2)`,
					sc.ID, r.date).Scan(&exists); err != nil {
					return fmt.Errorf("check run: %w", err)
				}
				if exists {
					return nil
				}
				var err error
				_, made, err = s.createTx(ctx, tx, CreateInput{Haul: sc.Template, ScheduledAt: r.at}, &sc.ID, &r.date)
				return err
			})
			if err != nil {
				errs = append(errs, err)
				continue
			}
			if made {
				total++
			}
		}
	}
	return total, errors.Join(errs...)
}

// RunScheduler creates due orders every interval until ctx is cancelled.
func (s *Service) RunScheduler(ctx context.Context, every time.Duration, log *slog.Logger) {
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		n, err := s.RunSchedules(ctx, time.Now())
		if err != nil && !errors.Is(err, context.Canceled) {
			log.Warn("run order schedules", "err", err)
		}
		if n > 0 {
			log.Info("scheduled orders created", "count", n)
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}
