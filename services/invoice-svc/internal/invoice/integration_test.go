//go:build integration

// Run with TEST_DATABASE_DSN set; skipped otherwise.
package invoice

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/tobiasworkstech/truck_work/pkg/audit"
	"github.com/tobiasworkstech/truck_work/pkg/events"
	"github.com/tobiasworkstech/truck_work/pkg/pg"
	"github.com/tobiasworkstech/truck_work/services/invoice-svc/internal/store"
)

func TestIntegrationDraftIsAnnouncedExactlyOnce(t *testing.T) {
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
	if err := store.RunMigrations(ctx, pool); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	repo := NewRepo(pool)
	// PublishWithTx only writes the outbox row, so no NATS is needed.
	svc := NewService(repo, pool, events.NewPublisher(nil, pool, "invoice-svc"), audit.NewRecorder("invoice-svc"))

	customer := uuid.NewString()
	inv, err := svc.CreateFromJob(ctx, uuid.NewString(), customer)
	if err != nil {
		t.Fatalf("CreateFromJob: %v", err)
	}

	announced := func() []events.InvoiceCreated {
		t.Helper()
		rows, err := pool.Query(ctx, `SELECT envelope FROM outbox_events WHERE subject = $1`, events.SubjectInvoiceCreated)
		if err != nil {
			t.Fatalf("outbox: %v", err)
		}
		defer rows.Close()
		var out []events.InvoiceCreated
		for rows.Next() {
			var raw []byte
			var env events.Envelope
			var ev events.InvoiceCreated
			if err := rows.Scan(&raw); err != nil {
				t.Fatalf("scan: %v", err)
			}
			if err := json.Unmarshal(raw, &env); err != nil {
				t.Fatalf("envelope: %v", err)
			}
			if err := json.Unmarshal(env.Data, &ev); err != nil {
				t.Fatalf("payload: %v", err)
			}
			if ev.InvoiceID == inv.ID.String() {
				out = append(out, ev)
			}
		}
		return out
	}
	if got := announced(); len(got) != 0 {
		t.Fatalf("draft announced %d times, want 0", len(got))
	}

	// The customer must not see the draft.
	page, err := svc.List(ctx, ListFilter{CustomerID: &customer, HideDrafts: true})
	if err != nil || len(page.Invoices) != 0 {
		t.Fatalf("customer list of a draft = %d rows, %v; want none", len(page.Invoices), err)
	}

	var wg sync.WaitGroup
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := svc.SetAmount(ctx, inv.ID, 120.50); err != nil {
				t.Errorf("SetAmount: %v", err)
			}
		}()
	}
	wg.Wait()

	corrected, err := svc.SetAmount(ctx, inv.ID, 99.99)
	if err != nil || corrected.Status != StatusPending || corrected.Amount != 99.99 {
		t.Fatalf("correction = %+v, %v", corrected, err)
	}
	got := announced()
	if len(got) != 1 || got[0].Amount != 120.50 || got[0].CustomerID != customer {
		t.Fatalf("announcements = %+v, want exactly one for 120.50", got)
	}
	var audits int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM audit_log WHERE action = 'invoice.set_amount' AND resource_id = $1`, inv.ID).Scan(&audits); err != nil || audits != 6 {
		t.Fatalf("audit rows = %d, %v; want 6", audits, err)
	}

	if _, err := pool.Exec(ctx, `UPDATE invoices SET status = 'paid' WHERE id = $1`, inv.ID); err != nil {
		t.Fatalf("mark paid: %v", err)
	}
	if _, err := svc.SetAmount(ctx, inv.ID, 1); !errors.Is(err, ErrInvalidStatus) {
		t.Errorf("SetAmount on paid = %v, want ErrInvalidStatus", err)
	}
	if _, err := svc.SetAmount(ctx, uuid.New(), 1); !errors.Is(err, ErrNotFound) {
		t.Errorf("SetAmount on unknown id = %v, want ErrNotFound", err)
	}
}
