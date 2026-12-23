//go:build integration

package orders

import (
	"context"
	"errors"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/tobiasworkstech/truck_work/pkg/audit"
	"github.com/tobiasworkstech/truck_work/pkg/events"
	"github.com/tobiasworkstech/truck_work/pkg/pg"
	"github.com/tobiasworkstech/truck_work/services/dispatch-svc/internal/jobs"
	"github.com/tobiasworkstech/truck_work/services/dispatch-svc/internal/store"
)

func newStack(t *testing.T) (*Service, *jobs.Service, uuid.UUID, context.Context) {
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
	rec := audit.NewRecorder("dispatch-svc")
	js := jobs.NewService(jobs.NewRepo(pool), pool, events.NewPublisher(nil, pool, "dispatch-svc"), rec)
	customer := uuid.New()
	if _, err := pool.Exec(ctx, `INSERT INTO customers (id, name) VALUES ($1, 'Orders Co')`, customer); err != nil {
		t.Fatal(err)
	}
	return NewService(NewRepo(pool), pool, rec, js), js, customer, ctx
}

// finish drives one load from pending to completed.
func finish(t *testing.T, svc *Service, js *jobs.Service, ctx context.Context, id uuid.UUID) {
	t.Helper()
	driver := uuid.New()
	if _, err := svc.pool.Exec(ctx, `INSERT INTO drivers (id, name) VALUES ($1, 'Order driver')`, driver); err != nil {
		t.Error(err)
		return
	}
	if _, err := js.Assign(ctx, id, driver); err != nil {
		t.Error(err)
		return
	}
	if _, err := js.Accept(ctx, id, &driver); err != nil {
		t.Error(err)
		return
	}
	for _, s := range []jobs.Status{jobs.StatusEnRoute, jobs.StatusOnSite, jobs.StatusCompleted} {
		if _, err := js.UpdateStatus(ctx, id, s, &driver, jobs.Why{}); err != nil {
			t.Error(err)
			return
		}
	}
}

func TestIntegrationOrderLifecycle(t *testing.T) {
	svc, js, customer, ctx := newStack(t)
	haul := Haul{CustomerID: customer, Pickup: "Quarry", Dropoff: "Site", Material: "gravel", LoadsOrdered: 3}

	o, err := svc.Create(ctx, CreateInput{Haul: haul})
	if err != nil {
		t.Fatal(err)
	}
	if o.LoadsPending != 3 || len(o.Jobs) != 3 || o.Jobs[2].LoadNumber != 3 || o.Status != StatusOpen {
		t.Fatalf("created %+v", o)
	}
	j, err := js.Get(ctx, o.Jobs[0].ID)
	if err != nil || j.OrderID == nil || *j.OrderID != o.ID || *j.Material != "gravel" || *j.LoadNumber != 1 {
		t.Fatalf("job of order = %+v, %v", j, err)
	}
	// The last two loads finishing together still close the order once all
	// are done.
	var wg sync.WaitGroup
	for _, l := range o.Jobs {
		wg.Go(func() { finish(t, svc, js, ctx, l.ID) })
	}
	wg.Wait()
	o, err = svc.Get(ctx, o.ID)
	if err != nil || o.Status != StatusCompleted || o.LoadsCompleted != 3 {
		t.Fatalf("after all loads: %+v, %v", o, err)
	}
	if _, err := svc.Cancel(ctx, o.ID, jobs.Why{}); !errors.Is(err, ErrNotOpen) {
		t.Fatalf("cancel a completed order = %v", err)
	}

	// Cancelling leaves the load under way alone.
	o, err = svc.Create(ctx, CreateInput{Haul: haul})
	if err != nil {
		t.Fatal(err)
	}
	driver := uuid.New()
	if _, err := svc.pool.Exec(ctx, `INSERT INTO drivers (id, name) VALUES ($1, 'On the road')`, driver); err != nil {
		t.Fatal(err)
	}
	road := o.Jobs[0].ID
	if _, err := js.Assign(ctx, road, driver); err != nil {
		t.Fatal(err)
	}
	if _, err := js.Accept(ctx, road, &driver); err != nil {
		t.Fatal(err)
	}
	if _, err := js.UpdateStatus(ctx, road, jobs.StatusEnRoute, &driver, jobs.Why{}); err != nil {
		t.Fatal(err)
	}
	for range 2 { // a repeat changes nothing
		o, err = svc.Cancel(ctx, o.ID, jobs.Why{Reason: "weather"})
		if err != nil || o.Status != StatusCancelled || o.LoadsCancelled != 2 || o.LoadsActive != 1 {
			t.Fatalf("cancelled: %+v, %v", o, err)
		}
	}
	if _, err := svc.Cancel(ctx, uuid.New(), jobs.Why{}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing order = %v", err)
	}
	if _, err := svc.Create(ctx, CreateInput{Haul: Haul{CustomerID: uuid.New(), Pickup: "A", Dropoff: "B", LoadsOrdered: 1}}); !errors.Is(err, ErrUnknownCustomer) {
		t.Fatalf("unknown customer = %v", err)
	}
}

func TestIntegrationScheduleRunsOncePerDay(t *testing.T) {
	svc, _, customer, ctx := newStack(t)
	soon := time.Now().UTC().Add(time.Hour)
	sc, err := svc.CreateSchedule(ctx, Schedule{
		Template: Haul{CustomerID: customer, Pickup: "Quarry", Dropoff: "Site", LoadsOrdered: 2},
		Weekdays: []int{1, 2, 3, 4, 5, 6, 7}, LocalTime: soon.Format("15:04"), Timezone: "UTC",
		StartDate: soon.AddDate(0, 0, -1).Format(dateLayout),
	})
	if err != nil {
		t.Fatal(err)
	}
	count := func() (orders, loads int) {
		if err := svc.pool.QueryRow(ctx, `SELECT count(DISTINCT o.id), count(j.id) FROM orders o
			JOIN jobs j ON j.order_id = o.id WHERE o.schedule_id = $1`, sc.ID).Scan(&orders, &loads); err != nil {
			t.Fatal(err)
		}
		return
	}
	// Replicas and restarts race for the same run.
	now := time.Now()
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if _, err := svc.RunSchedules(ctx, now); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if o, l := count(); o != 1 || l != 2 {
		t.Fatalf("orders %d loads %d, want 1 and 2", o, l)
	}
	var system int
	if err := svc.pool.QueryRow(ctx, `SELECT count(*) FROM job_events e JOIN jobs j ON j.id = e.job_id
		JOIN orders o ON o.id = j.order_id WHERE o.schedule_id = $1 AND e.actor_role = 'system'`, sc.ID).Scan(&system); err != nil || system != 2 {
		t.Fatalf("system timeline rows = %d, %v", system, err)
	}
	// Paused, the next day's run is not made; resumed, it is.
	if _, err := svc.SetActive(ctx, sc.ID, false); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.RunSchedules(ctx, now.Add(24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if o, _ := count(); o != 1 {
		t.Fatalf("paused schedule made %d orders", o)
	}
	if _, err := svc.SetActive(ctx, sc.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.RunSchedules(ctx, now.Add(24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if o, _ := count(); o != 2 {
		t.Fatalf("resumed schedule has %d orders, want 2", o)
	}
	list, err := svc.ListSchedules(ctx)
	if err != nil || len(list) == 0 || list[0].Template.Pickup != "Quarry" {
		t.Fatalf("list = %v, %v", list, err)
	}
	if _, err := svc.SetActive(ctx, uuid.New(), true); !errors.Is(err, ErrScheduleNotFound) {
		t.Fatalf("missing schedule = %v", err)
	}
}

func TestIntegrationLoadsCancelledOneByOneCloseTheOrder(t *testing.T) {
	svc, js, customer, ctx := newStack(t)
	haul := Haul{CustomerID: customer, Pickup: "Quarry", Dropoff: "Site", LoadsOrdered: 2}
	o, err := svc.Create(ctx, CreateInput{Haul: haul})
	if err != nil {
		t.Fatal(err)
	}
	for i, l := range o.Jobs {
		if _, err := js.UpdateStatus(ctx, l.ID, jobs.StatusCancelled, nil, jobs.Why{Reason: "weather"}); err != nil {
			t.Fatal(err)
		}
		want := StatusOpen
		if i == len(o.Jobs)-1 {
			want = StatusCancelled
		}
		got, err := svc.Get(ctx, o.ID)
		if err != nil || got.Status != want {
			t.Fatalf("after %d cancelled loads: %+v, %v", i+1, got, err)
		}
	}

	// One load done and the rest cancelled is a completed order.
	o, err = svc.Create(ctx, CreateInput{Haul: haul})
	if err != nil {
		t.Fatal(err)
	}
	finish(t, svc, js, ctx, o.Jobs[0].ID)
	if _, err := js.UpdateStatus(ctx, o.Jobs[1].ID, jobs.StatusCancelled, nil, jobs.Why{}); err != nil {
		t.Fatal(err)
	}
	if got, err := svc.Get(ctx, o.ID); err != nil || got.Status != StatusCompleted {
		t.Fatalf("one done, one cancelled: %+v, %v", got, err)
	}
}
