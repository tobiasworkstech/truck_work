//go:build integration

package incidents

import (
	"context"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/tobiasworkstech/truck_work/pkg/audit"
	"github.com/tobiasworkstech/truck_work/pkg/pg"
	"github.com/tobiasworkstech/truck_work/services/dispatch-svc/internal/store"
)

func TestIntegrationReportOncePerKeyAndResolve(t *testing.T) {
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
	svc := NewService(NewRepo(pool), pool, audit.NewRecorder("dispatch-svc"), nil)
	customer, job := uuid.New(), uuid.New()
	if _, err := pool.Exec(ctx, `INSERT INTO customers (id, name) VALUES ($1, 'Incident Co')`, customer); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO jobs (id, customer_id, status, pickup, dropoff, scheduled_at)
		VALUES ($1, $2, 'pending', 'A', 'B', $3)`, job, customer, time.Now()); err != nil {
		t.Fatal(err)
	}
	in := NewIncident{JobID: job, Kind: "delay", ReportedBy: "driver", Key: uuid.New()}
	var wg sync.WaitGroup
	var mu sync.Mutex
	ids := map[uuid.UUID]bool{}
	created := 0
	for range 8 {
		wg.Go(func() {
			i, first, err := svc.Report(ctx, in)
			if err != nil {
				t.Error(err)
				return
			}
			mu.Lock()
			defer mu.Unlock()
			ids[i.ID] = true
			if first {
				created++
			}
		})
	}
	wg.Wait()
	if created != 1 || len(ids) != 1 {
		t.Fatalf("created %d, ids %d", created, len(ids))
	}
	// Without a key every report is its own.
	in.Key = uuid.Nil
	for range 2 {
		if _, first, err := svc.Report(ctx, in); err != nil || !first {
			t.Fatalf("keyless: %v %v", first, err)
		}
	}
	list, err := svc.ForJob(ctx, job)
	if err != nil || len(list) != 3 || list[0].HasPhoto || list[0].Status != StatusOpen {
		t.Fatalf("for job = %+v, %v", list, err)
	}
	done, err := svc.Resolve(ctx, list[0].ID, "sorted", "staff")
	if err != nil || done.Status != StatusResolved || done.ResolvedAt == nil {
		t.Fatalf("resolve = %+v, %v", done, err)
	}
	again, err := svc.Resolve(ctx, list[0].ID, "changed", "staff")
	if err != nil || again.ResolvedNote != "sorted" {
		t.Fatalf("second resolve = %+v, %v", again, err)
	}
	if _, err := svc.Resolve(ctx, uuid.New(), "", "staff"); err != ErrNotFound {
		t.Fatalf("missing = %v", err)
	}
	page, err := svc.List(ctx, ListFilter{Status: StatusOpen, Limit: 1})
	if err != nil || len(page.Incidents) != 1 || page.Next.Empty() {
		t.Fatalf("open page = %+v, %v", page, err)
	}
}
