//go:build integration

package truck

import (
	"context"
	"errors"
	"os"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/tobiasworkstech/truck_work/pkg/cursor"
	"github.com/tobiasworkstech/truck_work/pkg/events"
	"github.com/tobiasworkstech/truck_work/pkg/pg"
	"github.com/tobiasworkstech/truck_work/services/truck-svc/internal/store"
)

func TestIntegrationInspections(t *testing.T) {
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
	svc := NewService(NewRepo(pool)).WithPublisher(events.NewPublisher(nil, pool, "truck-svc"))

	bob, joe := uuid.New(), uuid.New()
	bobID := bob.String()
	truck, err := svc.Create(ctx, CreateInput{Name: "T-int", Type: "dump", Status: StatusAvailable, DriverID: &bobID})
	if err != nil {
		t.Fatal(err)
	}
	mine, err := svc.Mine(ctx, bob)
	if err != nil || len(mine) != 1 {
		t.Fatalf("mine = %v %v", mine, err)
	}

	no := false
	in := InspectionInput{Kind: KindPre, Unsafe: true, Items: []InspectionItem{{Code: "brakes", OK: &no, Note: "secret note"}}}
	sub := Submission{TruckID: truck.ID, DriverID: &bob, By: bobID, Key: uuid.New()}

	other := Submission{TruckID: truck.ID, DriverID: &joe, By: joe.String()}
	if _, _, err := svc.Inspect(ctx, other, in); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another driver = %v", err)
	}

	// The same send many times at once: one record, one event.
	var wg sync.WaitGroup
	var mu sync.Mutex
	created := 0
	for range 10 {
		wg.Go(func() {
			_, isNew, err := svc.Inspect(ctx, sub, in)
			if err != nil {
				t.Error(err)
			}
			if isNew {
				mu.Lock()
				created++
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	if created != 1 {
		t.Fatalf("created = %d", created)
	}
	if got, _ := svc.Get(ctx, truck.ID); got.Status != StatusMaintenance {
		t.Fatalf("status = %s", got.Status)
	}
	var n, leaked int
	if err := pool.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE convert_from(envelope,'UTF8') LIKE '%secret note%')
		FROM outbox_events WHERE subject = $1 AND convert_from(envelope,'UTF8') LIKE '%' || $2 || '%'`,
		events.SubjectTruckDefectReported, truck.ID.String()).Scan(&n, &leaked); err != nil {
		t.Fatal(err)
	}
	if n != 1 || leaked != 0 {
		t.Fatalf("events = %d, leaked = %d", n, leaked)
	}

	// A new driver: the old one loses the truck, and sees nothing of theirs
	// through it; the record stays.
	if _, err := svc.SetDriver(ctx, truck.ID, &joe); err != nil {
		t.Fatal(err)
	}
	if mine, _ := svc.Mine(ctx, bob); len(mine) != 0 {
		t.Fatalf("old driver still has %v", mine)
	}
	joeBy := joe.String()
	if got, _, _ := svc.Inspections(ctx, truck.ID, &joeBy, 0, cursor.Cursor{}); len(got) != 0 {
		t.Fatalf("new driver reads %v", got)
	}
	if got, _, _ := svc.Inspections(ctx, truck.ID, nil, 0, cursor.Cursor{}); len(got) != 1 {
		t.Fatalf("staff read %v", got)
	}
	if got, err := svc.SetDriver(ctx, truck.ID, nil); err != nil || got.DriverID != nil {
		t.Fatalf("unassign = %v %v", got.DriverID, err)
	}

	if _, err := svc.UpdateStatus(ctx, truck.ID, StatusRetired); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SetDriver(ctx, truck.ID, &joe); !errors.Is(err, ErrRetired) {
		t.Fatalf("retired set driver = %v", err)
	}
	if _, err := svc.SetDriver(ctx, uuid.New(), nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown truck = %v", err)
	}
	if _, _, err := svc.Inspect(ctx, Submission{TruckID: truck.ID, By: "staff"}, in); !errors.Is(err, ErrRetired) {
		t.Fatalf("retired inspect = %v", err)
	}
}
