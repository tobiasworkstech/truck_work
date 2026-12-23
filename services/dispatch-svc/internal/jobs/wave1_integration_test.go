//go:build integration

package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/tobiasworkstech/truck_work/pkg/events"
)

// outbox returns the payloads of one job's events on a subject.
func outbox(t *testing.T, svc *Service, ctx context.Context, jobID uuid.UUID, subject string) []map[string]any {
	t.Helper()
	rows, err := svc.pool.Query(ctx, `
		SELECT convert_from(envelope, 'UTF8') FROM outbox_events
		WHERE source = 'dispatch-svc' AND subject = $1
		  AND convert_from(envelope, 'UTF8') LIKE '%'||$2||'%'
		ORDER BY created_at`, subject, jobID.String())
	if err != nil {
		t.Fatalf("outbox: %v", err)
	}
	defer rows.Close()
	var out []map[string]any
	for rows.Next() {
		var raw string
		var env events.Envelope
		data := map[string]any{}
		if err := rows.Scan(&raw); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal([]byte(raw), &env); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(env.Data, &data); err != nil {
			t.Fatal(err)
		}
		out = append(out, data)
	}
	return out
}

func timeline(t *testing.T, svc *Service, ctx context.Context, id uuid.UUID) []TimelineEvent {
	t.Helper()
	evs, err := svc.Timeline(ctx, id)
	if err != nil {
		t.Fatalf("timeline: %v", err)
	}
	return evs
}

// newDriver adds a driver of its own, so warnings do not depend on other tests.
func newDriver(t *testing.T, svc *Service, ctx context.Context) uuid.UUID {
	t.Helper()
	return seedDriver(t, svc, ctx, uuid.NewString(), "Wave One")
}

func newWaveJob(t *testing.T, svc *Service, ctx context.Context) Job {
	t.Helper()
	j, err := svc.Create(ctx, CreateInput{
		CustomerID: seedCustomer(t, svc.repo, ctx), Pickup: "A", Dropoff: "B", ScheduledAt: time.Now().Add(time.Hour),
	})
	if err != nil {
		t.Fatalf("create job: %v", err)
	}
	return j
}

// BUG-03 and BUG-04, FEAT-20: a repeated status is 200 and silent, and staff
// setting accepted goes through Accept.
func TestIntegrationSameStatusAndStaffAccept(t *testing.T) {
	svc, srv, ctx := newJobsServer(t)
	driver := newDriver(t, svc, ctx)
	job := newWaveJob(t, svc, ctx)
	path := "/jobs/" + job.ID.String() + "/status"
	const admin = "truckwork-dev-admin"
	post := func(body string, want int) {
		t.Helper()
		if code := do(t, srv, http.MethodPost, path, admin, body); code != want {
			t.Fatalf("POST %s = %d, want %d", body, code, want)
		}
	}

	post(`{"status":"accepted"}`, http.StatusConflict) // no driver yet
	if _, err := svc.Assign(ctx, job.ID, driver); err != nil {
		t.Fatal(err)
	}
	post(`{"status":"accepted"}`, http.StatusOK)
	post(`{"status":"accepted"}`, http.StatusOK)
	if n := len(outbox(t, svc, ctx, job.ID, events.SubjectJobAssigned)); n != 1 {
		t.Errorf("jobs.assigned = %d, want 1", n)
	}
	for _, s := range []string{"en_route", "en_route", "on_site", "completed", "completed"} {
		post(`{"status":"`+s+`"}`, http.StatusOK)
	}
	if n := len(outbox(t, svc, ctx, job.ID, events.SubjectJobCompleted)); n != 1 {
		t.Errorf("jobs.completed = %d, want 1", n)
	}
	changes := outbox(t, svc, ctx, job.ID, events.SubjectJobStatusChanged)
	if len(changes) != 4 {
		t.Fatalf("status_changed = %d, want 4", len(changes))
	}
	if changes[0]["driver_id"] != driver.String() || changes[0]["customer_id"] != job.CustomerID.String() {
		t.Errorf("status_changed lacks ids: %v", changes[0])
	}
	var got []Status
	for _, e := range timeline(t, svc, ctx, job.ID) {
		got = append(got, e.To)
		if e.ActorRole != roleStaff || e.At.IsZero() {
			t.Errorf("row %+v", e)
		}
	}
	want := []Status{StatusPending, StatusOffered, StatusAccepted, StatusEnRoute, StatusOnSite, StatusCompleted}
	if len(got) != len(want) {
		t.Fatalf("timeline = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("timeline = %v, want %v", got, want)
		}
	}
}

// BUG-22, FEAT-22, FEAT-25, BUG-29.
func TestIntegrationOfferReasonsAndWarnings(t *testing.T) {
	svc, srv, ctx := newJobsServer(t)
	bob := seedDriver(t, svc, ctx, bobSub, "Bob")
	job := newWaveJob(t, svc, ctx)

	first, err := svc.Assign(ctx, job.ID, bob)
	if err != nil {
		t.Fatal(err)
	}
	if first.OfferedAt == nil || first.OfferExpiresAt != nil {
		t.Errorf("no TTL: offered_at %v expires %v", first.OfferedAt, first.OfferExpiresAt)
	}
	if _, err := svc.Assign(ctx, job.ID, bob); err != nil {
		t.Fatal(err)
	}
	if n := len(outbox(t, svc, ctx, job.ID, events.SubjectJobOffered)); n != 1 {
		t.Errorf("jobs.offered after a repeat = %d, want 1", n)
	}
	if code := do(t, srv, http.MethodPost, "/jobs/"+job.ID.String()+"/reject", "truckwork-dev-driver-bob",
		`{"reason":"too_far","note":"40 miles"}`); code != http.StatusOK {
		t.Fatalf("reject = %d", code)
	}
	evs := timeline(t, svc, ctx, job.ID)
	last := evs[len(evs)-1]
	if last.To != StatusRejected || last.Reason != "too_far" || last.Note != "40 miles" || last.ActorRole != roleDriver {
		t.Errorf("rejection row %+v", last)
	}
	if code := do(t, srv, http.MethodPost, "/jobs/"+job.ID.String()+"/status", "truckwork-dev-admin",
		`{"status":"cancelled","reason":"no_driver"}`); code != http.StatusOK {
		t.Fatalf("cancel rejected job = %d", code)
	}
	changes := outbox(t, svc, ctx, job.ID, events.SubjectJobStatusChanged)
	if got := changes[len(changes)-1]["reason"]; got != "no_driver" {
		t.Errorf("status_changed reason = %v", got)
	}

	// A driver who is off duty and on a trip is warned about, never blocked.
	driver := newDriver(t, svc, ctx)
	busy := newWaveJob(t, svc, ctx)
	if _, err := svc.Assign(ctx, busy.ID, driver); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Accept(ctx, busy.ID, &driver); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.pool.Exec(ctx, `UPDATE drivers SET on_duty = false WHERE id = $1`, driver); err != nil {
		t.Fatal(err)
	}
	got, err := svc.Assign(ctx, newWaveJob(t, svc, ctx).ID, driver)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Warnings) != 2 || got.Warnings[0] != "off_duty" || got.Warnings[1] != "busy" {
		t.Errorf("warnings = %v", got.Warnings)
	}
}

// FEAT-24. The offer must be refused once lapsed, before and after the sweeper
// runs, and replicas must expire it once.
func TestIntegrationOfferExpiry(t *testing.T) {
	svc, _, ctx := newJobsServer(t)
	svc.WithOfferTTL(200 * time.Millisecond)
	driver := newDriver(t, svc, ctx)
	job := newWaveJob(t, svc, ctx)
	offer, err := svc.Assign(ctx, job.ID, driver)
	if err != nil {
		t.Fatal(err)
	}
	if offer.OfferExpiresAt == nil {
		t.Fatal("no expiry")
	}
	time.Sleep(300 * time.Millisecond)
	if _, err := svc.Accept(ctx, job.ID, &driver); !errors.Is(err, ErrOfferExpired) {
		t.Fatalf("accept before sweep = %v", err)
	}
	if _, err := svc.Accept(ctx, job.ID, nil); !errors.Is(err, ErrOfferExpired) {
		t.Fatalf("staff accept before sweep = %v", err)
	}

	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			if _, err := svc.ExpireOffers(ctx); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	got, err := svc.Get(ctx, job.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != StatusPending || got.DriverID != nil || got.OfferedAt != nil || got.OfferExpiresAt != nil {
		t.Fatalf("after sweep: %+v", got)
	}
	changes := outbox(t, svc, ctx, job.ID, events.SubjectJobStatusChanged)
	if len(changes) != 1 || changes[0]["reason"] != "offer_expired" || changes[0]["driver_id"] != driver.String() {
		t.Errorf("status_changed = %v", changes)
	}
	evs := timeline(t, svc, ctx, job.ID)
	if last := evs[len(evs)-1]; last.ActorRole != roleSystem || last.Reason != "offer_expired" || last.To != StatusPending {
		t.Errorf("row %+v", last)
	}
	if _, err := svc.Accept(ctx, job.ID, &driver); !errors.Is(err, ErrOfferExpired) {
		t.Errorf("accept after sweep = %v", err)
	}
	stranger := newDriver(t, svc, ctx)
	if _, err := svc.Accept(ctx, job.ID, &stranger); !errors.Is(err, ErrDriverMismatch) {
		t.Errorf("stranger accept = %v", err)
	}
}

// The sweeper and an accept race for the same lapsing offers: each job ends up
// exactly one way, with events to match.
func TestIntegrationSweeperRacesAccept(t *testing.T) {
	svc, _, ctx := newJobsServer(t)
	svc.WithOfferTTL(150 * time.Millisecond)
	const n = 30
	var wg sync.WaitGroup
	stop := make(chan struct{})
	var sweeping sync.WaitGroup
	sweeping.Go(func() {
		for {
			select {
			case <-stop:
				return
			default:
				if _, err := svc.ExpireOffers(ctx); err != nil {
					t.Error(err)
					return
				}
			}
		}
	})
	ids := make([]uuid.UUID, n)
	drivers := make([]uuid.UUID, n)
	for i := range n {
		ids[i], drivers[i] = newWaveJob(t, svc, ctx).ID, newDriver(t, svc, ctx)
	}
	for i := range n {
		wg.Go(func() {
			if _, err := svc.Assign(ctx, ids[i], drivers[i]); err != nil {
				t.Error(err)
				return
			}
			time.Sleep(time.Duration(100+i*4) * time.Millisecond)
			_, err := svc.Accept(ctx, ids[i], &drivers[i])
			if err != nil && !errors.Is(err, ErrOfferExpired) {
				t.Errorf("accept: %v", err)
			}
		})
	}
	wg.Wait()
	time.Sleep(200 * time.Millisecond)
	close(stop)
	sweeping.Wait()
	accepted, expired := 0, 0
	for i := range n {
		j, err := svc.Get(ctx, ids[i])
		if err != nil {
			t.Fatal(err)
		}
		assigned := len(outbox(t, svc, ctx, ids[i], events.SubjectJobAssigned))
		switch j.Status {
		case StatusAccepted:
			accepted++
			if assigned != 1 {
				t.Errorf("accepted job has %d jobs.assigned", assigned)
			}
		case StatusPending:
			expired++
			if assigned != 0 || j.DriverID != nil {
				t.Errorf("expired job: %d jobs.assigned, driver %v", assigned, j.DriverID)
			}
		default:
			t.Errorf("job is %s", j.Status)
		}
	}
	t.Logf("accepted %d, expired %d", accepted, expired)
}
