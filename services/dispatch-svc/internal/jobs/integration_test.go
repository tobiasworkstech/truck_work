//go:build integration

// Integration tests for the jobs Repo against a real Postgres. These are
// gated behind the `integration` build tag AND require TEST_DATABASE_DSN
// to be set, so the default `go test ./...` (and CI's unit job) never
// touches a database. Run them with:
//
//	TEST_DATABASE_DSN="postgres://truckwork:truckwork@localhost:5432/truckwork?sslmode=disable" \
//	  go test -tags=integration ./internal/jobs/...
//
// They prove the SQL layer end-to-end: insert, point-read, and — most
// importantly — that keyset pagination returns every row exactly once
// with no overlap or gaps across page boundaries.
package jobs

import (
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

	"github.com/tobiasworkstech/truck_work/pkg/audit"
	"github.com/tobiasworkstech/truck_work/pkg/auth"
	"github.com/tobiasworkstech/truck_work/pkg/cursor"
	"github.com/tobiasworkstech/truck_work/pkg/events"
	"github.com/tobiasworkstech/truck_work/pkg/pg"
	"github.com/tobiasworkstech/truck_work/services/dispatch-svc/internal/store"
)

func newRepo(t *testing.T) (*Repo, context.Context) {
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
	return NewRepo(pool), ctx
}

// seedCustomer inserts a customer row so job inserts satisfy the
// fk_jobs_customer foreign key, and returns its id.
func seedCustomer(t *testing.T, repo *Repo, ctx context.Context) uuid.UUID {
	t.Helper()
	id := uuid.New()
	if _, err := repo.pool.Exec(ctx,
		`INSERT INTO customers (id, name) VALUES ($1, $2)`, id, "Integration Test Co"); err != nil {
		t.Fatalf("seed customer: %v", err)
	}
	return id
}

func TestIntegrationCreateAndGet(t *testing.T) {
	repo, ctx := newRepo(t)
	customer := seedCustomer(t, repo, ctx) // before Begin: it takes its own connection

	tx, err := repo.pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	created, err := repo.CreateTx(ctx, tx, CreateInput{
		CustomerID:  customer,
		Pickup:      "Warehouse 1",
		Dropoff:     "Site B",
		ScheduledAt: time.Now().Add(time.Hour),
	})
	if err != nil {
		_ = tx.Rollback(ctx)
		t.Fatalf("CreateTx: %v", err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("commit: %v", err)
	}

	got, err := repo.Get(ctx, created.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.ID != created.ID || got.Status != StatusPending {
		t.Errorf("Get = %+v, want id=%v status=pending", got, created.ID)
	}
}

// Walk the whole list one page at a time and assert every inserted job is
// seen exactly once — the property keyset pagination must guarantee.
func TestIntegrationKeysetPaginationCoversAllRows(t *testing.T) {
	repo, ctx := newRepo(t)

	const n = 25
	customer := seedCustomer(t, repo, ctx) // scope to this run so other rows don't interfere
	base := time.Now().Add(24 * time.Hour)
	for i := 0; i < n; i++ {
		tx, err := repo.pool.Begin(ctx)
		if err != nil {
			t.Fatalf("begin: %v", err)
		}
		if _, err := repo.CreateTx(ctx, tx, CreateInput{
			CustomerID:  customer,
			Pickup:      "P",
			Dropoff:     "D",
			ScheduledAt: base.Add(time.Duration(i) * time.Minute),
		}); err != nil {
			_ = tx.Rollback(ctx)
			t.Fatalf("CreateTx %d: %v", i, err)
		}
		if err := tx.Commit(ctx); err != nil {
			t.Fatalf("commit %d: %v", i, err)
		}
	}

	seen := map[uuid.UUID]int{}
	var cur cursor.Cursor // zero cursor = first page
	pages := 0
	for {
		page, err := repo.List(ctx, ListFilter{CustomerID: &customer, Limit: 10, Cursor: cur})
		if err != nil {
			t.Fatalf("List: %v", err)
		}
		for _, j := range page.Jobs {
			seen[j.ID]++
		}
		pages++
		if page.Next.Empty() {
			break
		}
		cur = page.Next
		if pages > n { // guard against an infinite loop on a pagination bug
			t.Fatal("pagination did not terminate")
		}
	}

	if len(seen) != n {
		t.Errorf("saw %d distinct jobs across %d pages, want %d", len(seen), pages, n)
	}
	for id, count := range seen {
		if count != 1 {
			t.Errorf("job %v returned %d times, want exactly once", id, count)
		}
	}
}

// --- Full-stack ownership tests -------------------------------------
//
// These run the real Repo→Service→Handler pipeline behind the dev-login
// verifier (same shape as payout-svc's integration tests) to prove the
// driver-ownership guard on POST /jobs/{id}/status: a driver can only
// move — and in particular complete, which triggers the invoice/payout
// fan-out — a job assigned to them. Staff (admin/dispatcher) bypass the
// ownership check, but never the FSM.

const (
	bobSub = "22222222-2222-2222-2222-222222222222" // truckwork-dev-driver-bob
	joeSub = "55555555-5555-5555-5555-555555555555" // truckwork-dev-driver-joe
)

// newJobsServer boots the full HTTP stack on a real Postgres. The
// Publisher gets a nil JetStream handle: PublishWithTx only writes
// outbox rows, which is exactly what the atomicity asserts inspect.
func newJobsServer(t *testing.T) (*Service, *httptest.Server, context.Context) {
	t.Helper()
	repo, ctx := newRepo(t)
	svc := NewService(repo, repo.pool, events.NewPublisher(nil, repo.pool, "dispatch-svc"), audit.NewRecorder("dispatch-svc"))
	h := NewHandler(svc, slog.New(slog.NewTextHandler(io.Discard, nil)))
	mux := http.NewServeMux()
	h.Register(mux, auth.NewDevVerifier().Middleware)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return svc, srv, ctx
}

// seedDriver upserts a driver row for a dev-token sub so the
// fk_jobs_driver constraint is satisfied in fresh CI databases.
func seedDriver(t *testing.T, svc *Service, ctx context.Context, sub, name string) uuid.UUID {
	t.Helper()
	id := uuid.MustParse(sub)
	if _, err := svc.pool.Exec(ctx,
		`INSERT INTO drivers (id, name) VALUES ($1, $2) ON CONFLICT (id) DO NOTHING`, id, name); err != nil {
		t.Fatalf("seed driver %s: %v", name, err)
	}
	return id
}

func TestIntegrationStatusTransitionsAreOwnerOnly(t *testing.T) {
	svc, srv, ctx := newJobsServer(t)

	customer := seedCustomer(t, svc.repo, ctx)
	bob := seedDriver(t, svc, ctx, bobSub, "Bob")
	seedDriver(t, svc, ctx, joeSub, "Joe")

	job, err := svc.Create(ctx, CreateInput{
		CustomerID:  customer,
		Pickup:      "Warehouse 1",
		Dropoff:     "Site B",
		ScheduledAt: time.Now().Add(time.Hour),
	})
	if err != nil {
		t.Fatalf("create job: %v", err)
	}
	if _, err := svc.Assign(ctx, job.ID, bob); err != nil {
		t.Fatalf("assign to bob: %v", err)
	}
	if _, err := svc.Accept(ctx, job.ID, &bob); err != nil {
		t.Fatalf("bob accepts: %v", err)
	}

	statusPath := "/jobs/" + job.ID.String() + "/status"

	// Joe is not the assigned driver: every transition must be refused
	// with 403 and must not move the job.
	if code := do(t, srv, http.MethodPost, statusPath, "truckwork-dev-driver-joe", `{"status":"en_route"}`); code != http.StatusForbidden {
		t.Fatalf("joe sets en_route on bob's job = %d, want 403", code)
	}
	if j, err := svc.Get(ctx, job.ID); err != nil || j.Status != StatusAccepted {
		t.Fatalf("after joe's attempt: status %q err %v, want still accepted", j.Status, err)
	}

	// Bob owns the job: the normal happy path works.
	if code := do(t, srv, http.MethodPost, statusPath, "truckwork-dev-driver-bob", `{"status":"en_route"}`); code != http.StatusOK {
		t.Fatalf("bob sets en_route = %d, want 200", code)
	}

	// Staff bypass ownership (dispatchers fix up state all the time).
	if code := do(t, srv, http.MethodPost, statusPath, "truckwork-dev-admin", `{"status":"on_site"}`); code != http.StatusOK {
		t.Fatalf("admin sets on_site = %d, want 200", code)
	}

	// Joe cannot complete bob's job — completion is what mints the
	// invoice and the payout draft downstream.
	if code := do(t, srv, http.MethodPost, statusPath, "truckwork-dev-driver-joe", `{"status":"completed"}`); code != http.StatusForbidden {
		t.Fatalf("joe completes bob's job = %d, want 403", code)
	}
	if code := do(t, srv, http.MethodPost, statusPath, "truckwork-dev-driver-bob", `{"status":"completed"}`); code != http.StatusOK {
		t.Fatalf("bob completes own job = %d, want 200", code)
	}

	// Exactly one jobs.completed event — Joe's refused attempts rolled
	// back, so payout-svc will draft exactly one payout for Bob.
	var n int
	if err := svc.pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM outbox_events
		WHERE source = 'dispatch-svc' AND subject = $1
		  AND convert_from(envelope, 'UTF8') LIKE '%'||$2||'%'`,
		events.SubjectJobCompleted, job.ID.String(),
	).Scan(&n); err != nil {
		t.Fatalf("count outbox rows: %v", err)
	}
	if n != 1 {
		t.Errorf("jobs.completed outbox rows = %d, want exactly 1", n)
	}
}

// A driver token whose job simply doesn't exist must get 404, not 403 —
// and an unassigned job must read as mismatch for any driver.
func TestIntegrationStatusOnUnassignedJobIsForbiddenForDrivers(t *testing.T) {
	svc, srv, ctx := newJobsServer(t)

	customer := seedCustomer(t, svc.repo, ctx)
	job, err := svc.Create(ctx, CreateInput{
		CustomerID:  customer,
		Pickup:      "P",
		Dropoff:     "D",
		ScheduledAt: time.Now().Add(time.Hour),
	})
	if err != nil {
		t.Fatalf("create job: %v", err)
	}

	path := "/jobs/" + job.ID.String() + "/status"
	if code := do(t, srv, http.MethodPost, path, "truckwork-dev-driver-bob", `{"status":"en_route"}`); code != http.StatusForbidden {
		t.Errorf("driver on unassigned job = %d, want 403", code)
	}
	if code := do(t, srv, http.MethodPost, "/jobs/"+uuid.NewString()+"/status", "truckwork-dev-driver-bob", `{"status":"en_route"}`); code != http.StatusNotFound {
		t.Errorf("driver on missing job = %d, want 404", code)
	}
}

// Get and List return the names on a job to whoever may read it, names
// only, and stay scoped to the caller. Drivers and customers get no
// access to the directories for this.
func TestIntegrationJobNamesAndScoping(t *testing.T) {
	svc, srv, ctx := newJobsServer(t)

	const customerSub = "11111111-1111-1111-1111-111111111111" // truckwork-dev-customer
	customer := uuid.MustParse(customerSub)
	if _, err := svc.pool.Exec(ctx,
		`INSERT INTO customers (id, name) VALUES ($1, 'Acme Freight') ON CONFLICT (id) DO NOTHING`, customer); err != nil {
		t.Fatalf("seed customer: %v", err)
	}
	other := seedCustomer(t, svc.repo, ctx)
	bob := seedDriver(t, svc, ctx, bobSub, "Bob")
	seedDriver(t, svc, ctx, joeSub, "Joe")
	var customerName, bobName string
	if err := svc.pool.QueryRow(ctx, `SELECT c.name, d.name FROM customers c, drivers d WHERE c.id = $1 AND d.id = $2`,
		customer, bob).Scan(&customerName, &bobName); err != nil {
		t.Fatalf("read names: %v", err)
	}

	newJob := func(customerID uuid.UUID) Job {
		j, err := svc.Create(ctx, CreateInput{
			CustomerID: customerID, Pickup: "A", Dropoff: "B",
			ScheduledAt: time.Now().Add(time.Hour),
		})
		if err != nil {
			t.Fatalf("create job: %v", err)
		}
		return j
	}

	unassigned := newJob(customer)
	got, err := svc.Get(ctx, unassigned.ID)
	if err != nil {
		t.Fatalf("Get unassigned: %v", err)
	}
	if got.DriverName != nil || got.CustomerName == nil || *got.CustomerName != customerName {
		t.Errorf("unassigned job names = %v, %v; want the customer only", got.CustomerName, got.DriverName)
	}

	assigned := newJob(customer)
	if _, err := svc.Assign(ctx, assigned.ID, bob); err != nil {
		t.Fatalf("assign: %v", err)
	}
	foreign := newJob(other)

	fetch := func(path, token string, out any) int {
		req, err := http.NewRequest(http.MethodGet, srv.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+token)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if res.StatusCode == http.StatusOK {
			if err := json.NewDecoder(res.Body).Decode(out); err != nil {
				t.Fatal(err)
			}
		}
		return res.StatusCode
	}

	for _, token := range []string{"truckwork-dev-customer", "truckwork-dev-driver-bob"} {
		var one map[string]any
		if code := fetch("/jobs/"+assigned.ID.String(), token, &one); code != http.StatusOK {
			t.Fatalf("%s get own job = %d", token, code)
		}
		if one["customer_name"] != customerName || one["driver_name"] != bobName {
			t.Errorf("%s: names = %v, %v", token, one["customer_name"], one["driver_name"])
		}
		for key := range one {
			if key == "email" || key == "phone" || key == "customer_email" || key == "driver_phone" {
				t.Errorf("%s: response exposes %q", token, key)
			}
		}
		var page struct{ Jobs []Job }
		if code := fetch("/jobs?limit=500", token, &page); code != http.StatusOK {
			t.Fatalf("%s list = %d", token, code)
		}
		seen := false
		for _, j := range page.Jobs {
			if j.ID == foreign.ID {
				t.Errorf("%s: list includes another customer's job", token)
			}
			if j.ID == assigned.ID {
				seen = j.DriverName != nil && *j.DriverName == bobName
			}
		}
		if !seen {
			t.Errorf("%s: list is missing the job or its driver name", token)
		}
		if code := fetch("/jobs/"+foreign.ID.String(), token, &one); code != http.StatusNotFound {
			t.Errorf("%s get another's job = %d, want 404", token, code)
		}
	}
	var none map[string]any
	if code := fetch("/jobs/"+assigned.ID.String(), "truckwork-dev-driver-joe", &none); code != http.StatusNotFound {
		t.Errorf("unassigned driver get = %d, want 404", code)
	}
}
