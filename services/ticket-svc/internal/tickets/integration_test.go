//go:build integration

// Needs a database that dispatch-svc has already migrated: ticket-svc's own
// migrations read its jobs table.
package tickets

import (
	"context"
	"errors"
	"os"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/tobiasworkstech/truck_work/pkg/audit"
	"github.com/tobiasworkstech/truck_work/pkg/events"
	"github.com/tobiasworkstech/truck_work/pkg/pg"
	"github.com/tobiasworkstech/truck_work/services/ticket-svc/internal/store"
)

func newService(t *testing.T) (*Service, context.Context) {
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
	pub := events.NewPublisher(nil, pool, "ticket-svc")
	return NewService(NewRepo(pool), pool, pub, audit.NewRecorder("ticket-svc"), nil, nil), ctx
}

func TestIntegrationPhotoKeyAppendsOnce(t *testing.T) {
	svc, ctx := newService(t)
	tk, _, err := svc.EnsureForAssignedJob(ctx, uuid.New(), uuid.New(), nil, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	key := uuid.New()
	var wg sync.WaitGroup
	stored := make([]string, 10)
	for i := range stored {
		wg.Go(func() {
			_, object, err := svc.AppendPhotoOnce(ctx, tk.ID, key, "obj-"+uuid.NewString())
			if err != nil {
				t.Error(err)
			}
			stored[i] = object
		})
	}
	wg.Wait()
	got, err := svc.Get(ctx, tk.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.PhotoKeys) != 1 {
		t.Fatalf("photo_keys = %v", got.PhotoKeys)
	}
	for _, s := range stored {
		if s != got.PhotoKeys[0] {
			t.Errorf("repeat returned %q, want %q", s, got.PhotoKeys[0])
		}
	}
	if object, err := svc.PhotoUpload(ctx, tk.ID, key); err != nil || object != got.PhotoKeys[0] {
		t.Errorf("PhotoUpload = %q, %v", object, err)
	}
	if object, err := svc.PhotoUpload(ctx, tk.ID, uuid.New()); err != nil || object != "" {
		t.Errorf("unused key = %q, %v", object, err)
	}
	other, _, err := svc.EnsureForAssignedJob(ctx, uuid.New(), uuid.New(), nil, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	if t2, _, err := svc.AppendPhotoOnce(ctx, other.ID, key, "obj-other"); err != nil || len(t2.PhotoKeys) != 1 {
		t.Errorf("same key on another ticket: %v %v", t2.PhotoKeys, err)
	}
}

// BUG-05.
func TestIntegrationSecondCompletionEmitsNothing(t *testing.T) {
	svc, ctx := newService(t)
	tk, _, err := svc.EnsureForAssignedJob(ctx, uuid.New(), uuid.New(), nil, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	done, refused := 0, 0
	for range 6 {
		wg.Go(func() {
			_, err := svc.Complete(ctx, tk.ID, "n")
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				done++
			case errors.Is(err, ErrAlreadyCompleted):
				refused++
			default:
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if done != 1 || refused != 5 {
		t.Fatalf("done %d refused %d", done, refused)
	}
	var n int
	if err := svc.pool.QueryRow(ctx, `SELECT count(*) FROM outbox_events WHERE subject = $1 AND convert_from(envelope,'UTF8') LIKE '%'||$2||'%'`,
		events.SubjectTicketCompleted, tk.ID.String()).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Errorf("tickets.completed = %d, want 1", n)
	}
	if _, err := svc.Complete(ctx, uuid.New(), ""); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing ticket = %v", err)
	}
}
