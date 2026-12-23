//go:build integration

package tickets

import (
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/tobiasworkstech/truck_work/pkg/events"
)

func TestIntegrationReviewAndJobFilter(t *testing.T) {
	svc, ctx := newService(t)
	job, driver, customer, stranger := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	tk, _, err := svc.EnsureForAssignedJob(ctx, job, driver, &customer, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name string
		f    ListFilter
		want int
	}{
		{"staff", ListFilter{JobID: &job}, 1},
		{"owner", ListFilter{JobID: &job, CustomerID: &customer}, 1},
		{"stranger", ListFilter{JobID: &job, CustomerID: &stranger}, 0},
		{"its driver", ListFilter{JobID: &job, DriverID: &driver}, 1},
		{"another driver", ListFilter{JobID: &job, DriverID: &stranger}, 0},
	} {
		page, err := svc.List(ctx, c.f)
		if err != nil || len(page.Tickets) != c.want {
			t.Fatalf("%s = %d %v", c.name, len(page.Tickets), err)
		}
	}

	if _, err := svc.Dispute(ctx, tk.ID, &customer, "wrong"); !errors.Is(err, ErrNotCompleted) {
		t.Fatalf("unfinished = %v", err)
	}
	if _, err := svc.pool.Exec(ctx, `UPDATE tickets SET status = 'completed' WHERE id = $1`, tk.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Dispute(ctx, tk.ID, &stranger, "wrong"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("stranger = %v", err)
	}
	for range 2 {
		got, err := svc.Dispute(ctx, tk.ID, &customer, "secret reason")
		if err != nil || got.ReviewStatus != ReviewDisputed {
			t.Fatalf("dispute = %v %v", got.ReviewStatus, err)
		}
	}
	got, err := svc.Resolve(ctx, tk.ID, "secret note", OutcomeDeclined)
	if err != nil || got.ResolvedOutcome != OutcomeDeclined || got.ReviewStatus != ReviewResolved {
		t.Fatalf("resolve = %+v %v", got, err)
	}
	if _, err := svc.Resolve(ctx, tk.ID, "x", OutcomeUpheld); !errors.Is(err, ErrReviewState) {
		t.Fatalf("twice = %v", err)
	}
	if _, err := svc.Confirm(ctx, tk.ID, &customer); !errors.Is(err, ErrReviewState) {
		t.Fatalf("confirm after = %v", err)
	}
	var n, leaked int
	if err := svc.pool.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE convert_from(envelope,'UTF8') LIKE '%secret%')
		FROM outbox_events WHERE subject IN ($1, $2) AND convert_from(envelope,'UTF8') LIKE '%' || $3 || '%'`,
		events.SubjectTicketDisputed, events.SubjectDisputeResolved, tk.ID.String()).Scan(&n, &leaked); err != nil {
		t.Fatal(err)
	}
	if n != 2 || leaked != 0 {
		t.Fatalf("events = %d, leaked = %d", n, leaked)
	}
}
