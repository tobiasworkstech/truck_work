//go:build integration

package messages

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/tobiasworkstech/truck_work/pkg/cursor"
	"github.com/tobiasworkstech/truck_work/pkg/pg"
	"github.com/tobiasworkstech/truck_work/services/dispatch-svc/internal/store"
)

func TestIntegrationMessages(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_DSN")
	if dsn == "" {
		t.Skip("TEST_DATABASE_DSN not set; skipping integration test")
	}
	ctx := context.Background()
	pool, err := pg.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := store.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	repo := NewRepo(pool)
	exec := func(q string, args ...any) {
		if _, err := pool.Exec(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	bob, joe, customer, job := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	exec(`INSERT INTO customers (id, name) VALUES ($1, 'c')`, customer)
	exec(`INSERT INTO drivers (id, name) VALUES ($1, 'Bob'), ($2, 'Joe')`, bob, joe)
	exec(`INSERT INTO jobs (id, customer_id, driver_id, driver_since, pickup, dropoff, scheduled_at, status)
		VALUES ($1, $2, $3, clock_timestamp(), 'a', 'b', now(), 'accepted')`, job, customer, bob)

	staff := Viewer{Sub: uuid.NewString(), Name: "alice"}
	asBob := Viewer{Sub: bob.String(), DriverID: &bob}
	asJoe := Viewer{Sub: joe.String(), DriverID: &joe}

	if _, _, err := repo.Send(ctx, job, staff, "for bob", uuid.Nil); err != nil {
		t.Fatal(err)
	}
	key := uuid.New()
	first, created, err := repo.Send(ctx, job, asBob, "on my way", key)
	if err != nil || !created || first.SenderName != "Bob" || first.Sender != SenderDriver {
		t.Fatalf("send = %+v %v %v", first, created, err)
	}
	again, created, err := repo.Send(ctx, job, asBob, "on my way", key)
	if err != nil || created || again.ID != first.ID {
		t.Fatalf("repeat = %v %v", created, err)
	}
	page, err := repo.List(ctx, job, asBob, 1, cursor.Cursor{})
	if err != nil || len(page.Messages) != 1 || page.Next.Empty() || page.LastReadAt != nil {
		t.Fatalf("page = %+v %v", page, err)
	}
	older, err := repo.List(ctx, job, asBob, 1, page.Next)
	if err != nil || len(older.Messages) != 1 || older.Messages[0].SenderName != dispatchName || !older.Next.Empty() {
		t.Fatalf("older = %+v %v", older, err)
	}
	if _, err := repo.MarkRead(ctx, job, asBob); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.List(ctx, job, asJoe, 0, cursor.Cursor{}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("stranger = %v", err)
	}

	// Reassigned: Joe sees only what follows, Bob nothing.
	exec(`UPDATE jobs SET driver_id = $2, driver_since = clock_timestamp() WHERE id = $1`, job, joe)
	if _, err := repo.List(ctx, job, asBob, 0, cursor.Cursor{}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("old driver = %v", err)
	}
	if _, _, err := repo.Send(ctx, job, asBob, "late", uuid.Nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("old driver send = %v", err)
	}
	if p, err := repo.List(ctx, job, asJoe, 0, cursor.Cursor{}); err != nil || len(p.Messages) != 0 {
		t.Fatalf("new driver reads old messages: %+v %v", p, err)
	}
	if _, _, err := repo.Send(ctx, job, staff, "for joe", uuid.Nil); err != nil {
		t.Fatal(err)
	}
	if p, _ := repo.List(ctx, job, asJoe, 0, cursor.Cursor{}); len(p.Messages) != 1 {
		t.Fatalf("new driver = %+v", p)
	}
	if p, _ := repo.List(ctx, job, staff, 0, cursor.Cursor{}); len(p.Messages) != 3 {
		t.Fatalf("staff = %d", len(p.Messages))
	}

	exec(`UPDATE job_messages SET created_at = now() - interval '100 days' WHERE job_id = $1`, job)
	if n, err := repo.Purge(ctx, time.Now().AddDate(0, 0, -90)); err != nil || n < 3 {
		t.Fatalf("purge = %d %v", n, err)
	}
}
