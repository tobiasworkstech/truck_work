//go:build integration

package truck

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/tobiasworkstech/truck_work/pkg/pg"
	"github.com/tobiasworkstech/truck_work/services/truck-svc/internal/store"
)

// A repeat that finds its record only at the insert, after locking the truck,
// must read it back on the transaction: the service here has one connection.
func TestIntegrationInspectRepeatOnOneConnection(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_DSN")
	if dsn == "" {
		t.Skip("TEST_DATABASE_DSN not set; skipping integration test")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	// The test's own connections: they play the earlier send.
	other, err := pg.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(other.Close)
	if other.Config().MaxConns < 2 {
		// One connection holds the lock while another watches for the waiter.
		cfg := other.Config()
		cfg.MaxConns = 2
		if other, err = pgxpool.NewWithConfig(ctx, cfg); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(other.Close)
	}
	if err := store.Migrate(ctx, other); err != nil {
		t.Fatal(err)
	}
	cfg := other.Config()
	cfg.MaxConns = 1
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	svc := NewService(NewRepo(pool))

	truck, err := svc.Create(ctx, CreateInput{Name: "T-pool", Type: "dump", Status: StatusAvailable})
	if err != nil {
		t.Fatal(err)
	}
	sub := Submission{TruckID: truck.ID, By: uuid.NewString(), Key: uuid.New()}

	tx, err := other.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	var holder int
	if err := tx.QueryRow(ctx, `SELECT pg_backend_pid() FROM trucks WHERE id = $1 FOR UPDATE`, truck.ID).Scan(&holder); err != nil {
		t.Fatal(err)
	}
	earlier := uuid.New()
	if _, err := tx.Exec(ctx, `INSERT INTO truck_inspections (id, truck_id, kind, items, defects, unsafe, note, submitted_by, idempotency_key)
		VALUES ($1, $2, $3, '[]', 0, false, '', $4, $5)`, earlier, truck.ID, KindPre, sub.By, sub.Key); err != nil {
		t.Fatal(err)
	}

	type result struct {
		i       Inspection
		created bool
		err     error
	}
	done := make(chan result, 1)
	go func() {
		i, created, err := svc.Inspect(ctx, sub, InspectionInput{Kind: KindPre})
		done <- result{i, created, err}
	}()
	// Commit only once the send is past its first look and waits for the truck.
	for blocked := false; !blocked; {
		if err := other.QueryRow(ctx,
			`SELECT EXISTS (SELECT 1 FROM pg_stat_activity WHERE $1 = ANY(pg_blocking_pids(pid)))`,
			holder).Scan(&blocked); err != nil {
			t.Fatal(err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	got := <-done
	if got.err != nil || got.created || got.i.ID != earlier {
		t.Fatalf("repeat = %v, %v, %v", got.i.ID, got.created, got.err)
	}
}
