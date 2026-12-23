//go:build integration

package tickets

import (
	"testing"

	"github.com/google/uuid"
)

func TestIntegrationTicketFollowsReassignment(t *testing.T) {
	svc, ctx := newService(t)
	job, bob, joe := uuid.New(), uuid.New(), uuid.New()
	ensure := func(driver uuid.UUID, seq int64) {
		t.Helper()
		if _, _, err := svc.EnsureForAssignedJob(ctx, job, driver, nil, nil, seq); err != nil {
			t.Fatal(err)
		}
	}
	read := func() (n int, tk Ticket) {
		t.Helper()
		if err := svc.pool.QueryRow(ctx, `SELECT count(*) FROM tickets WHERE job_id = $1`, job).Scan(&n); err != nil {
			t.Fatal(err)
		}
		tk, err := scanTicket(svc.pool.QueryRow(ctx, `SELECT `+ticketCols+` FROM tickets WHERE job_id = $1`, job))
		if err != nil {
			t.Fatal(err)
		}
		return n, tk
	}
	listed := func(driver uuid.UUID) int {
		t.Helper()
		p, err := svc.List(ctx, ListFilter{DriverID: &driver})
		if err != nil {
			t.Fatal(err)
		}
		return len(p.Tickets)
	}
	ensure(bob, 10)
	if err := svc.Unassign(ctx, job, 20); err != nil {
		t.Fatal(err)
	}
	ensure(bob, 10) // redelivered
	if _, tk := read(); !tk.DriverReleased || listed(bob) != 0 {
		t.Fatalf("after unassign: released %v", tk.DriverReleased)
	}
	ensure(joe, 30)
	if err := svc.Unassign(ctx, job, 20); err != nil { // late
		t.Fatal(err)
	}
	ensure(bob, 10) // late
	if n, tk := read(); n != 1 || tk.DriverID != joe || tk.DriverReleased || listed(bob) != 0 || listed(joe) != 1 {
		t.Fatalf("tickets %d: %+v", n, tk)
	}

	// The removal can arrive before the ticket was ever made.
	job = uuid.New()
	if err := svc.Unassign(ctx, job, 20); err != nil {
		t.Fatal(err)
	}
	ensure(bob, 10)
	if _, tk := read(); !tk.DriverReleased {
		t.Fatal("a late assignment gave the old driver a live ticket")
	}
	ensure(joe, 30)
	if _, tk := read(); tk.DriverID != joe || tk.DriverReleased {
		t.Fatalf("new driver: %+v", tk)
	}

	// A completed ticket stays with whoever completed it.
	job = uuid.New()
	ensure(bob, 10)
	_, tk := read()
	if _, err := svc.Complete(ctx, tk.ID, ""); err != nil {
		t.Fatal(err)
	}
	if err := svc.Unassign(ctx, job, 20); err != nil {
		t.Fatal(err)
	}
	ensure(joe, 30)
	if n, tk := read(); n != 1 || tk.DriverID != bob || !tk.DriverReleased {
		t.Fatalf("completed ticket: %d %+v", n, tk)
	}
}
