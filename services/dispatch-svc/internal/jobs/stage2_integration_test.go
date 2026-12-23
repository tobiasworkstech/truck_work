//go:build integration

package jobs

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/tobiasworkstech/truck_work/pkg/events"
)

func TestIntegrationReassignAndDetention(t *testing.T) {
	svc, _, ctx := newJobsServer(t)
	svc.WithOfferTTL(time.Hour).WithDetention(DetentionRates{FreeMinutes: 30, CustomerCentsPerHr: 6000, DriverCentsPerHr: 3000})
	first, second := newDriver(t, svc, ctx), newDriver(t, svc, ctx)
	job := newWaveJob(t, svc, ctx)

	if _, err := svc.Reassign(ctx, job.ID, second, "r"); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("reassign a pending job = %v", err)
	}
	must := func(_ any, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(svc.Assign(ctx, job.ID, first))
	if _, err := svc.Reassign(ctx, job.ID, second, "r"); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("reassign an offered job = %v", err)
	}
	must(svc.Accept(ctx, job.ID, &first))
	must(svc.UpdateStatus(ctx, job.ID, StatusEnRoute, &first, Why{}))
	must(svc.UpdateStatus(ctx, job.ID, StatusOnSite, &first, Why{}))
	// Pretend the first driver arrived 40 minutes ago.
	must(svc.pool.Exec(ctx, `UPDATE job_events SET at = at - interval '40 minutes' WHERE job_id = $1 AND to_status = 'on_site'`, job.ID))
	d, err := svc.Detention(ctx, job.ID)
	if err != nil || !d.Running || d.OnSiteMinutes != 41 || d.BillableMinutes != 11 || d.CustomerCents != 1100 || d.DriverCents != 550 {
		t.Fatalf("running detention = %+v, %v", d, err)
	}

	if _, err := svc.Reassign(ctx, job.ID, first, "r"); !errors.Is(err, ErrSameDriver) {
		t.Fatalf("same driver = %v", err)
	}
	if _, err := svc.Reassign(ctx, job.ID, uuid.New(), "r"); !errors.Is(err, ErrUnknownDriver) {
		t.Fatalf("unknown driver = %v", err)
	}
	out, err := svc.Reassign(ctx, job.ID, second, "truck broke down")
	if err != nil || out.Status != StatusOffered || *out.DriverID != second || out.OfferExpiresAt == nil {
		t.Fatalf("reassign = %+v, %v", out, err)
	}
	gone := outbox(t, svc, ctx, job.ID, events.SubjectJobUnassigned)
	if len(gone) != 1 || gone[0]["driver_id"] != first.String() {
		t.Fatalf("jobs.unassigned = %v", gone)
	}
	evs := timeline(t, svc, ctx, job.ID)
	last := evs[len(evs)-1]
	if last.Reason != reasonReassigned || last.From != StatusOnSite || last.To != StatusOffered || *last.DriverID != second {
		t.Fatalf("timeline row = %+v", last)
	}
	// The old driver can do nothing more.
	if _, err := svc.UpdateStatus(ctx, job.ID, StatusEnRouteDropoff, &first, Why{}); !errors.Is(err, ErrDriverMismatch) {
		t.Fatalf("old driver status = %v", err)
	}
	if _, err := svc.Accept(ctx, job.ID, &first); !errors.Is(err, ErrDriverMismatch) {
		t.Fatalf("old driver accept = %v", err)
	}

	must(svc.Accept(ctx, job.ID, &second))
	assigned := outbox(t, svc, ctx, job.ID, events.SubjectJobAssigned)
	seq := func(m map[string]any) float64 { v, _ := m["seq"].(float64); return v }
	if len(assigned) != 2 || !(seq(assigned[0]) < seq(gone[0]) && seq(gone[0]) < seq(assigned[1])) {
		t.Fatalf("event order: assigned %v unassigned %v", assigned, gone)
	}
	must(svc.UpdateStatus(ctx, job.ID, StatusEnRoute, &second, Why{}))
	must(svc.UpdateStatus(ctx, job.ID, StatusOnSite, &second, Why{}))
	// The second driver waits 35 minutes, 5 past their own allowance.
	must(svc.pool.Exec(ctx, `UPDATE job_events SET at = at - interval '35 minutes' WHERE job_id = $1 AND to_status = 'on_site' AND driver_id = $2`, job.ID, second))
	must(svc.UpdateStatus(ctx, job.ID, StatusCompleted, &second, Why{}))
	// The first wait ended when the job was moved; the clock did not run on. The
	// customer's charge covers both waits, the payout only the second driver's.
	d, err = svc.Detention(ctx, job.ID)
	if err != nil || d.Running || d.BillableMinutes != 46 || d.CustomerCents != 4600 || d.DriverBillableMinutes != 6 || d.DriverCents != 300 {
		t.Fatalf("final detention = %+v, %v", d, err)
	}
	done := outbox(t, svc, ctx, job.ID, events.SubjectJobCompleted)
	if len(done) != 1 || done[0]["driver_id"] != second.String() || done[0]["detention_minutes"] != float64(46) ||
		done[0]["detention_customer_cents"] != float64(4600) || done[0]["detention_driver_minutes"] != float64(6) ||
		done[0]["detention_driver_cents"] != float64(300) {
		t.Fatalf("jobs.completed = %v", done)
	}
}

func TestIntegrationPositionsAndSuggestions(t *testing.T) {
	svc, _, ctx := newJobsServer(t)
	near, far, stale, off := newDriver(t, svc, ctx), newDriver(t, svc, ctx), newDriver(t, svc, ctx), newDriver(t, svc, ctx)
	if _, err := svc.pool.Exec(ctx, `UPDATE drivers SET on_duty = false WHERE id = $1`, off); err != nil {
		t.Fatal(err)
	}
	ping := func(driver uuid.UUID, lat float64, at time.Time) {
		t.Helper()
		data, _ := json.Marshal(events.TrackingPinged{DriverID: driver.String(), Latitude: lat, Longitude: -87, PingedAt: at})
		env, _ := json.Marshal(events.Envelope{ID: uuid.NewString(), Data: data})
		if err := svc.repo.ApplyPing(ctx, env); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now()
	ping(near, 41.001, now.Add(-time.Minute))
	ping(near, 45, now.Add(-2*time.Minute)) // older: ignored
	ping(far, 41.5, now)
	ping(stale, 41.0, now.Add(-31*time.Minute))
	ping(off, 41.0, now)
	if err := svc.repo.ApplyPing(ctx, []byte("junk")); err != nil {
		t.Fatalf("junk must be dropped, not retried: %v", err)
	}

	lat, lng := 41.0, -87.0
	job := newWaveJob(t, svc, ctx)
	job.PickupLat, job.PickupLng = &lat, &lng
	got, err := svc.SuggestedDrivers(ctx, job)
	if err != nil {
		t.Fatal(err)
	}
	at := map[uuid.UUID]int{}
	by := map[uuid.UUID]SuggestedDriver{}
	for i, d := range got {
		at[d.DriverID], by[d.DriverID] = i, d
	}
	if !(at[near] < at[far] && at[far] < at[stale] && at[stale] < at[off]) {
		t.Errorf("order: near %d far %d stale %d off %d", at[near], at[far], at[stale], at[off])
	}
	if d := by[near]; d.DistanceMeters == nil || *d.DistanceMeters > 200 {
		t.Errorf("near = %+v", d)
	}
	if d := by[stale]; d.DistanceMeters != nil || d.PositionAt != nil {
		t.Errorf("stale position used: %+v", d)
	}
}

func TestIntegrationAssignUnknownDriverIsBadRequest(t *testing.T) {
	svc, srv, ctx := newJobsServer(t)
	job := newWaveJob(t, svc, ctx)
	if _, err := svc.Assign(ctx, job.ID, uuid.New()); !errors.Is(err, ErrUnknownDriver) {
		t.Fatalf("assign an unknown driver = %v", err)
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, srv.URL+"/jobs/"+job.ID.String()+"/assign",
		strings.NewReader(`{"driver_id":"`+uuid.NewString()+`"}`))
	req.Header.Set("Authorization", "Bearer truckwork-dev-admin")
	res, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", res.StatusCode)
	}
}
