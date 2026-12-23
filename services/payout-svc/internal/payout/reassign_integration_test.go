//go:build integration

package payout

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/tobiasworkstech/truck_work/pkg/events"
)

func TestIntegrationPayoutFollowsReassignment(t *testing.T) {
	svc, srv, ctx := newStack(t)
	c := NewConsumer(nil, svc, slog.New(slog.NewTextHandler(io.Discard, nil)))
	job := uuid.New()
	send := func(f func([]byte) error, payload any) {
		t.Helper()
		data, _ := json.Marshal(payload)
		env, _ := json.Marshal(events.Envelope{ID: uuid.NewString(), Data: data})
		if err := f(env); err != nil {
			t.Fatal(err)
		}
	}
	assigned := func(driver string, seq int64) {
		send(func(b []byte) error { return c.applyJobAssigned(ctx, b) },
			events.JobAssigned{JobID: job.String(), DriverID: driver, Seq: seq})
	}
	assigned(bobSub, 10)
	// Staff draft a payout early, for Bob.
	code, body := request(t, srv, http.MethodPost, "/payouts", "truckwork-dev-admin",
		`{"driver_id":"`+bobSub+`","job_id":"`+job.String()+`","amount":50}`)
	if code != http.StatusCreated {
		t.Fatalf("create = %d %s", code, body)
	}
	var p Payout
	if err := json.Unmarshal(body, &p); err != nil {
		t.Fatal(err)
	}
	one := "/payouts/" + p.ID.String()
	if code, _ := request(t, srv, http.MethodGet, one, bobToken, ""); code != http.StatusOK {
		t.Fatalf("own payout = %d", code)
	}

	send(func(b []byte) error { return c.applyJobUnassigned(ctx, b) },
		events.JobUnassigned{JobID: job.String(), DriverID: bobSub, Seq: 20})
	assigned(bobSub, 10) // redelivered
	if code, _ := request(t, srv, http.MethodGet, one, bobToken, ""); code != http.StatusNotFound {
		t.Fatalf("old driver get = %d, want 404", code)
	}
	if _, list := request(t, srv, http.MethodGet, "/payouts?limit=500", bobToken, ""); strings.Contains(string(list), p.ID.String()) {
		t.Fatal("old driver still lists the payout")
	}
	if _, err := svc.MarkPaid(ctx, p.ID); !errors.Is(err, ErrReassigned) {
		t.Fatalf("pay while reassigned = %v", err)
	}

	assigned(joeSub, 30)
	assigned(bobSub, 10) // late
	done := events.JobCompleted{JobID: job.String(), DriverID: joeSub, Seq: 40, DetentionMinutes: 40, DetentionDriverMinutes: 11, DetentionDriverCents: 550}
	for range 2 {
		send(func(b []byte) error { return c.applyJobCompleted(ctx, b) }, done)
	}
	got, err := svc.Get(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.DriverID.String() != joeSub || got.Status != StatusDraft || got.Amount != 50 ||
		got.DetentionSuggestedCents == nil || *got.DetentionSuggestedCents != 550 || *got.DetentionMinutes != 11 {
		t.Fatalf("after completion: %+v", got)
	}
	var n int
	if err := svc.pool.QueryRow(ctx, `SELECT count(*) FROM payouts WHERE job_id = $1`, job).Scan(&n); err != nil || n != 1 {
		t.Fatalf("payouts for job = %d, %v", n, err)
	}
	if code, body := request(t, srv, http.MethodGet, one, joeToken, ""); code != http.StatusOK || strings.Contains(string(body), "detention") {
		t.Fatalf("driver sees %d %s", code, body)
	}
	if _, body := request(t, srv, http.MethodGet, one, "truckwork-dev-admin", ""); !strings.Contains(string(body), `"detention_suggested_cents":550`) {
		t.Fatalf("staff sees %s", body)
	}
	if _, list := request(t, srv, http.MethodGet, "/payouts?limit=500", joeToken, ""); strings.Contains(string(list), "detention") {
		t.Fatal("driver list carries the suggestion")
	}
}
