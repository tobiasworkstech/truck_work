//go:build integration

// Integration tests for tracking-svc against a real Postgres+PostGIS.
// Gated behind the `integration` build tag AND TEST_DATABASE_DSN, so
// the default `go test ./...` (and CI's unit job) never touches a
// database. Run with:
//
//	TEST_DATABASE_DSN="postgres://truckwork:truckwork@localhost:5432/truckwork?sslmode=disable" \
//	  go test -tags=integration ./internal/tracking/...
//
// These prove what the nil-Service unit tests cannot: the job-access
// projection written by the JOBS-stream consumer, the history
// ownership matrix built on it, and that ping identity is pinned to
// the JWT subject (a body-supplied driver_id cannot spoof rows).
package tracking

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/tobiasworkstech/truck_work/pkg/auth"
	"github.com/tobiasworkstech/truck_work/pkg/events"
	"github.com/tobiasworkstech/truck_work/pkg/pg"
	"github.com/tobiasworkstech/truck_work/services/tracking-svc/internal/store"
)

const (
	carolToken = "truckwork-dev-customer"   // sub 11111111-…
	bobToken   = "truckwork-dev-driver-bob" // sub 22222222-…
	joeToken   = "truckwork-dev-driver-joe" // sub 55555555-…
	carolSub   = "11111111-1111-1111-1111-111111111111"
	bobSub     = "22222222-2222-2222-2222-222222222222"
)

// newStack boots the real Repo→Service→Handler pipeline behind the
// dev-login verifier, plus a Consumer whose apply funcs are driven
// directly with envelope bytes (no NATS needed).
func newStack(t *testing.T) (*Repo, *Consumer, *httptest.Server, context.Context) {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_DSN")
	if dsn == "" {
		t.Skip("TEST_DATABASE_DSN not set; skipping integration test")
	}
	ctx := context.Background()
	pool, err := pg.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(pool.Close)
	if err := store.Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	repo := NewRepo(pool)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	svc := NewService(repo, pool, events.NewPublisher(nil, pool, "tracking-svc"))
	h := NewHandler(svc, logger)
	mux := http.NewServeMux()
	h.Register(mux, auth.NewDevVerifier().Middleware)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return repo, NewConsumer(nil, repo, logger), srv, ctx
}

// envelope wraps a payload the way the JOBS-stream producers do.
func envelope(t *testing.T, subject string, payload any) []byte {
	t.Helper()
	data, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	b, err := json.Marshal(events.Envelope{
		ID:     uuid.NewString(),
		Type:   subject,
		Source: "dispatch-svc",
		Time:   time.Now().UTC(),
		Data:   data,
	})
	if err != nil {
		t.Fatalf("marshal envelope: %v", err)
	}
	return b
}

// seedJobAccess replays jobs.created (customer Carol) + jobs.assigned
// (driver Bob) through the real consumer apply funcs and returns the
// job id — also proving the projection itself.
func seedJobAccess(t *testing.T, c *Consumer, ctx context.Context) uuid.UUID {
	t.Helper()
	jobID := uuid.New()
	created := envelope(t, events.SubjectJobCreated, events.JobCreated{
		JobID: jobID.String(), CustomerID: carolSub, Pickup: "P", Dropoff: "D",
	})
	if err := c.applyJobCreated(ctx, created); err != nil {
		t.Fatalf("applyJobCreated: %v", err)
	}
	assigned := envelope(t, events.SubjectJobAssigned, events.JobAssigned{
		JobID: jobID.String(), CustomerID: carolSub, DriverID: bobSub,
	})
	if err := c.applyJobAssigned(ctx, assigned); err != nil {
		t.Fatalf("applyJobAssigned: %v", err)
	}
	return jobID
}

func get(t *testing.T, srv *httptest.Server, path, token string) int {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, srv.URL+path, nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("do request: %v", err)
	}
	defer resp.Body.Close()
	return resp.StatusCode
}

func TestIntegrationJobAccessProjectionIsIdempotent(t *testing.T) {
	repo, consumer, _, ctx := newStack(t)

	jobID := seedJobAccess(t, consumer, ctx)
	// replay both events — at-least-once delivery must not corrupt the row.
	seedAgain := envelope(t, events.SubjectJobAssigned, events.JobAssigned{
		JobID: jobID.String(), DriverID: bobSub, // no customer on this one
	})
	if err := consumer.applyJobAssigned(ctx, seedAgain); err != nil {
		t.Fatalf("replay applyJobAssigned: %v", err)
	}

	a, err := repo.GetJobAccess(ctx, jobID)
	if err != nil {
		t.Fatalf("GetJobAccess: %v", err)
	}
	// COALESCE keeps the customer learned from jobs.created even though
	// the replayed assigned event didn't carry one.
	if a.CustomerID == nil || a.CustomerID.String() != carolSub {
		t.Errorf("customer_id = %v, want %s", a.CustomerID, carolSub)
	}
	if a.DriverID == nil || a.DriverID.String() != bobSub {
		t.Errorf("driver_id = %v, want %s", a.DriverID, bobSub)
	}
}

// The history ownership matrix: assigned driver and owning customer
// read their job; a foreign driver and unknown jobs read as 404; staff
// read everything.
func TestIntegrationHistoryOwnership(t *testing.T) {
	_, consumer, srv, ctx := newStack(t)

	jobID := seedJobAccess(t, consumer, ctx)
	path := "/tracking/history/" + jobID.String()

	cases := []struct {
		name, token, path string
		want              int
	}{
		{"assigned driver", bobToken, path, http.StatusOK},
		{"owning customer", carolToken, path, http.StatusOK},
		{"foreign driver", joeToken, path, http.StatusNotFound},
		{"admin", "truckwork-dev-admin", path, http.StatusOK},
		{"customer, unknown job", carolToken, "/tracking/history/" + uuid.NewString(), http.StatusNotFound},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if code := get(t, srv, c.path, c.token); code != c.want {
				t.Errorf("%s GET %s = %d, want %d", c.name, c.path, code, c.want)
			}
		})
	}
}

// A driver's ping is recorded under their JWT subject no matter what
// driver_id the body claims — Bob cannot plant GPS rows as Joe.
func TestIntegrationPingIdentityIsPinnedToClaims(t *testing.T) {
	repo, consumer, srv, ctx := newStack(t)

	jobID := seedJobAccess(t, consumer, ctx)

	body, _ := json.Marshal(map[string]any{
		"job_id":    jobID.String(),
		"driver_id": "55555555-5555-5555-5555-555555555555", // spoof attempt: joe
		"latitude":  41.8781,
		"longitude": -87.6298,
	})
	req, err := http.NewRequest(http.MethodPost, srv.URL+"/tracking/ping", bytes.NewReader(body))
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+bobToken)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("do request: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("ping = %d, want 201", resp.StatusCode)
	}

	locs, err := repo.GetJobHistory(ctx, jobID.String())
	if err != nil {
		t.Fatalf("GetJobHistory: %v", err)
	}
	if len(locs) != 1 {
		t.Fatalf("history rows = %d, want 1", len(locs))
	}
	if locs[0].DriverID != bobSub {
		t.Errorf("recorded driver_id = %s, want bob (%s) — body spoof must be ignored", locs[0].DriverID, bobSub)
	}
}

// Drivers may only ping jobs assigned to them — a foreign or unknown
// job reads as 404 (no GPS row written, no geofence automation fired).
// Staff bypass so simulators and fix-ups keep working.
func TestIntegrationPingIsOwnerOnly(t *testing.T) {
	repo, consumer, srv, ctx := newStack(t)

	jobID := seedJobAccess(t, consumer, ctx) // assigned to Bob

	ping := func(token, job string) int {
		t.Helper()
		body, _ := json.Marshal(map[string]any{
			"job_id": job, "latitude": 41.0, "longitude": -87.0,
		})
		req, err := http.NewRequest(http.MethodPost, srv.URL+"/tracking/ping", bytes.NewReader(body))
		if err != nil {
			t.Fatalf("new request: %v", err)
		}
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("do request: %v", err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}

	if code := ping(joeToken, jobID.String()); code != http.StatusNotFound {
		t.Errorf("joe pings bob's job = %d, want 404", code)
	}
	if code := ping(bobToken, uuid.NewString()); code != http.StatusNotFound {
		t.Errorf("bob pings unknown job = %d, want 404", code)
	}
	if code := ping(bobToken, jobID.String()); code != http.StatusCreated {
		t.Errorf("bob pings own job = %d, want 201", code)
	}
	if code := ping("truckwork-dev-admin", jobID.String()); code != http.StatusCreated {
		t.Errorf("admin pings any job = %d, want 201 (staff bypass)", code)
	}

	// Joe's refused ping must not have written a row.
	locs, err := repo.GetJobHistory(ctx, jobID.String())
	if err != nil {
		t.Fatalf("GetJobHistory: %v", err)
	}
	for _, l := range locs {
		if l.DriverID == "55555555-5555-5555-5555-555555555555" {
			t.Errorf("refused ping wrote a GPS row for joe: %+v", l)
		}
	}
}
