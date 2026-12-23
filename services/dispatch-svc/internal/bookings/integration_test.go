//go:build integration

package bookings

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

func newService(t *testing.T) (*Service, context.Context, uuid.UUID) {
	t.Helper()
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
	pub := events.NewPublisher(nil, pool, "dispatch-svc")
	rec := audit.NewRecorder("dispatch-svc")
	js := jobs.NewService(jobs.NewRepo(pool), pool, pub, rec)
	customer := uuid.New()
	if _, err := pool.Exec(ctx, `INSERT INTO customers (id, name) VALUES ($1, 'Booking Co')`, customer); err != nil {
		t.Fatal(err)
	}
	return NewService(NewRepo(pool), pool, pub, rec, js), ctx, customer
}

func request(customer uuid.UUID) CreateInput {
	return CreateInput{CustomerID: customer, Pickup: "A", Dropoff: "B", Material: "gravel", RequestedFor: time.Now().Add(time.Hour)}
}

func (s *Service) count(t *testing.T, ctx context.Context, query string, args ...any) int {
	t.Helper()
	var n int
	if err := s.pool.QueryRow(ctx, query, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

const outboxCount = `SELECT count(*) FROM outbox_events WHERE subject = $1 AND convert_from(envelope,'UTF8') LIKE '%'||$2||'%'`

func TestIntegrationPendingCapHoldsUnderConcurrency(t *testing.T) {
	svc, ctx, customer := newService(t)
	var wg sync.WaitGroup
	var mu sync.Mutex
	made, refused := 0, 0
	for range maxPending + 10 {
		wg.Go(func() {
			_, err := svc.Create(ctx, request(customer))
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				made++
			case errors.Is(err, ErrTooMany):
				refused++
			default:
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if made != maxPending || refused != 10 {
		t.Errorf("made %d refused %d", made, refused)
	}
	if _, err := svc.Create(ctx, request(uuid.New())); !errors.Is(err, ErrUnknownCustomer) {
		t.Errorf("unknown customer = %v", err)
	}
	// Paging returns each row once.
	seen := map[uuid.UUID]bool{}
	f := ListFilter{CustomerID: &customer, Limit: 7}
	for {
		page, err := svc.List(ctx, f)
		if err != nil {
			t.Fatal(err)
		}
		for _, b := range page.Bookings {
			if seen[b.ID] {
				t.Fatal("row repeated")
			}
			seen[b.ID] = true
		}
		if page.Next.Empty() {
			break
		}
		f.Cursor = page.Next
	}
	if len(seen) != maxPending {
		t.Errorf("listed %d", len(seen))
	}
}

func TestIntegrationDecisionsAreFinal(t *testing.T) {
	svc, ctx, customer := newService(t)
	b, err := svc.Create(ctx, request(customer))
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	approved := 0
	var jobID uuid.UUID
	for range 8 {
		wg.Go(func() {
			got, j, err := svc.Approve(ctx, b.ID, ApproveInput{}, "staff-sub")
			mu.Lock()
			defer mu.Unlock()
			if errors.Is(err, ErrDecided) {
				return
			}
			if err != nil {
				t.Error(err)
				return
			}
			approved++
			jobID = j.ID
			if got.JobID == nil || *got.JobID != j.ID || got.Status != StatusApproved ||
				j.CustomerID != customer || !j.ScheduledAt.Equal(b.RequestedFor) {
				t.Errorf("approval %+v job %+v", got, j)
			}
		})
	}
	wg.Wait()
	if approved != 1 {
		t.Fatalf("approved %d times", approved)
	}
	if n := svc.count(t, ctx, `SELECT count(*) FROM jobs WHERE customer_id = $1`, customer); n != 1 {
		t.Errorf("%d jobs", n)
	}
	if n := svc.count(t, ctx, outboxCount, events.SubjectJobCreated, jobID.String()); n != 1 {
		t.Errorf("%d jobs.created", n)
	}
	if n := svc.count(t, ctx, `SELECT count(*) FROM job_events WHERE job_id = $1`, jobID); n != 1 {
		t.Errorf("%d timeline rows", n)
	}
	if _, err := svc.Decline(ctx, b.ID, "no", "s"); !errors.Is(err, ErrDecided) {
		t.Errorf("decline after approve = %v", err)
	}
	if _, err := svc.Withdraw(ctx, b.ID, &customer, "s"); !errors.Is(err, ErrDecided) {
		t.Errorf("withdraw after approve = %v", err)
	}

	c, _ := svc.Create(ctx, request(customer))
	stranger := uuid.New()
	if _, err := svc.Withdraw(ctx, c.ID, &stranger, "x"); !errors.Is(err, ErrNotFound) {
		t.Errorf("foreign withdraw = %v", err)
	}
	got, err := svc.Decline(ctx, c.ID, "no truck", "staff-sub")
	if err != nil || got.Status != StatusDeclined || got.DeclineReason != "no truck" || got.DecidedAt == nil {
		t.Errorf("decline = %+v %v", got, err)
	}
	if n := svc.count(t, ctx, outboxCount, events.SubjectBookingDeclined, c.ID.String()); n != 1 {
		t.Errorf("%d bookings.declined", n)
	}
	d, _ := svc.Create(ctx, request(customer))
	if got, err := svc.Withdraw(ctx, d.ID, &customer, "me"); err != nil || got.Status != StatusWithdrawn {
		t.Errorf("withdraw = %+v %v", got, err)
	}
	if _, _, err := svc.Approve(ctx, uuid.New(), ApproveInput{}, "s"); !errors.Is(err, ErrNotFound) {
		t.Errorf("approve missing = %v", err)
	}
}

// Pins placed while approving reach the stored job.
func TestIntegrationApproveWithPins(t *testing.T) {
	svc, ctx, customer := newService(t)
	b, err := svc.Create(ctx, request(customer))
	if err != nil {
		t.Fatal(err)
	}
	lat, lng := 41.5, -87.25
	_, j, err := svc.Approve(ctx, b.ID, ApproveInput{DropoffLat: &lat, DropoffLng: &lng}, "staff-sub")
	if err != nil {
		t.Fatal(err)
	}
	if n := svc.count(t, ctx, `SELECT count(*) FROM jobs WHERE id = $1 AND dropoff_lat = $2 AND dropoff_lng = $3`, j.ID, lat, lng); n != 1 {
		t.Errorf("job pins not stored: %+v", j)
	}
}
