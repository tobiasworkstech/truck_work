//go:build integration

package incidents

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/tobiasworkstech/truck_work/pkg/audit"
	"github.com/tobiasworkstech/truck_work/services/dispatch-svc/internal/store"
)

// With a pool of one connection, anything that goes back to the pool while its
// own transaction is open waits until the deadline.
func TestIntegrationReportAndResolveOnOneConnection(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_DSN")
	if dsn == "" {
		t.Skip("TEST_DATABASE_DSN not set; skipping integration test")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatalf("parse dsn: %v", err)
	}
	cfg.MaxConns = 1
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(pool.Close)
	if err := store.Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	customer, job := uuid.New(), uuid.New()
	if _, err := pool.Exec(ctx, `INSERT INTO customers (id, name) VALUES ($1, 'Incident Co')`, customer); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO jobs (id, customer_id, status, pickup, dropoff, scheduled_at)
		VALUES ($1, $2, 'pending', 'A', 'B', now())`, job, customer); err != nil {
		t.Fatal(err)
	}
	svc := NewService(NewRepo(pool), pool, audit.NewRecorder("dispatch-svc"), nil)

	in := NewIncident{JobID: job, Kind: "delay", ReportedBy: "driver", Key: uuid.New()}
	first, created, err := svc.Report(ctx, in)
	if err != nil || !created {
		t.Fatalf("report = %v, %v", created, err)
	}
	repeat, created, err := svc.Report(ctx, in)
	if err != nil || created || repeat.ID != first.ID {
		t.Fatalf("repeat = %+v, %v, %v", repeat, created, err)
	}
	if done, err := svc.Resolve(ctx, first.ID, "sorted", "staff"); err != nil || done.Status != StatusResolved {
		t.Fatalf("resolve = %+v, %v", done, err)
	}
	if again, err := svc.Resolve(ctx, first.ID, "changed", "staff"); err != nil || again.ResolvedNote != "sorted" {
		t.Fatalf("second resolve = %+v, %v", again, err)
	}
	if _, err := svc.Resolve(ctx, uuid.New(), "", "staff"); err != ErrNotFound {
		t.Fatalf("missing = %v", err)
	}
}
