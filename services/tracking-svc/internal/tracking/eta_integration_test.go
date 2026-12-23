//go:build integration

package tracking

import (
	"encoding/json"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/tobiasworkstech/truck_work/pkg/events"
)

const joeSub = "55555555-5555-5555-5555-555555555555"

func TestIntegrationETAAndReassignment(t *testing.T) {
	_, consumer, srv, ctx := newStack(t)
	job := uuid.New()
	id := job.String()
	apply := func(f func() error) {
		t.Helper()
		if err := f(); err != nil {
			t.Fatal(err)
		}
	}
	lat, lng := 41.1, -87.0
	assigned := func(driver string, seq int64) []byte {
		return envelope(t, events.SubjectJobAssigned, events.JobAssigned{
			JobID: id, CustomerID: carolSub, DriverID: driver, Seq: seq,
			PickupLat: &lat, PickupLng: &lng, DropoffLat: &lat, DropoffLng: &lng,
		})
	}
	status := func(to string, seq int64) []byte {
		return envelope(t, events.SubjectJobStatusChanged, events.JobStatusChanged{JobID: id, To: to, Seq: seq})
	}
	apply(func() error { return consumer.applyJobAssigned(ctx, assigned(bobSub, 10)) })

	path := "/tracking/eta/" + id
	if code := get(t, srv, path, carolToken); code != http.StatusNotFound {
		t.Fatalf("eta before the trip = %d", code)
	}
	apply(func() error { return consumer.applyStatusChanged(ctx, status("en_route", 11)) })
	if code := get(t, srv, path, carolToken); code != http.StatusNotFound {
		t.Fatalf("eta without a position = %d", code)
	}
	if _, err := consumer.repo.pool.Exec(ctx, `INSERT INTO location_history (job_id, driver_id, geom, accuracy, heading, speed, pinged_at)
		VALUES ($1, $2, ST_SetSRID(ST_MakePoint(-87, 41), 4326), 0, 0, 0, $3)`, job, bobSub, time.Now().Add(-10*time.Minute)); err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequest(http.MethodGet, srv.URL+path, nil)
	req.Header.Set("Authorization", "Bearer "+carolToken)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	var eta ETA
	if err := json.Unmarshal(body, &eta); err != nil || res.StatusCode != 200 {
		t.Fatalf("eta = %d %s", res.StatusCode, body)
	}
	if eta.Target != "pickup" || eta.Source != "estimate" || !eta.Stale || eta.RemainingMeters < 14000 || eta.RemainingSeconds < 1000 {
		t.Fatalf("eta = %+v", eta)
	}
	if code := get(t, srv, path, joeToken); code != http.StatusNotFound {
		t.Fatalf("another driver = %d", code)
	}

	// Taken from Bob. Neither a redelivery of his assignment nor an older
	// status may undo that.
	apply(func() error { return consumer.repo.RevokeDriver(ctx, job, 20) })
	apply(func() error { return consumer.applyStatusChanged(ctx, status("offered", 20)) })
	apply(func() error { return consumer.applyJobAssigned(ctx, assigned(bobSub, 10)) })
	apply(func() error { return consumer.applyStatusChanged(ctx, status("en_route", 11)) })
	history := "/tracking/history/" + id
	for name, p := range map[string]string{"history": history, "eta": path} {
		if code := get(t, srv, p, bobToken); code != http.StatusNotFound {
			t.Fatalf("old driver %s = %d", name, code)
		}
	}
	if code := get(t, srv, path, carolToken); code != http.StatusNotFound {
		t.Fatalf("eta while offered = %d", code)
	}
	apply(func() error { return consumer.applyJobAssigned(ctx, assigned(joeSub, 30)) })
	apply(func() error { return consumer.repo.RevokeDriver(ctx, job, 20) }) // late
	apply(func() error { return consumer.applyStatusChanged(ctx, status("en_route", 31)) })
	if code := get(t, srv, history, joeToken); code != http.StatusOK {
		t.Fatalf("new driver history = %d", code)
	}
	// Bob's position is not Joe's: no estimate until Joe reports one.
	if code := get(t, srv, path, carolToken); code != http.StatusNotFound {
		t.Fatalf("eta from the old driver's position = %d", code)
	}
}
