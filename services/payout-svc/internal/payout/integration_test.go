//go:build integration

// Integration tests for payout-svc against a real Postgres. Gated
// behind the `integration` build tag AND TEST_DATABASE_DSN, so the
// default `go test ./...` (and CI's unit job) never touches a database.
// Run with:
//
//	TEST_DATABASE_DSN="postgres://truckwork:truckwork@localhost:5432/truckwork?sslmode=disable" \
//	  go test -tags=integration ./internal/payout/...
//
// These prove what the nil-Service unit tests cannot: the driver-
// scoping rewrite in list/get (server-side, see CONTRIBUTING.md), the
// draft→pending→paid status machine in SetAmount/MarkPaid, the
// payouts.paid outbox enqueue committing atomically with the row
// update, and CreateFromJob's UNIQUE(job_id) idempotency.
package payout

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/tobiasworkstech/truck_work/pkg/audit"
	"github.com/tobiasworkstech/truck_work/pkg/auth"
	"github.com/tobiasworkstech/truck_work/pkg/events"
	"github.com/tobiasworkstech/truck_work/pkg/pg"
	"github.com/tobiasworkstech/truck_work/services/payout-svc/internal/store"
)

const (
	bobToken = "truckwork-dev-driver-bob" // sub 22222222-…
	joeToken = "truckwork-dev-driver-joe" // sub 55555555-…
	bobSub   = "22222222-2222-2222-2222-222222222222"
	joeSub   = "55555555-5555-5555-5555-555555555555"
)

// newStack boots the real Repo→Service→Handler pipeline behind the
// dev-login verifier. The Publisher gets a nil JetStream handle on
// purpose: PublishWithTx only writes the outbox row, so no NATS is
// needed — which is exactly the atomicity property under test.
func newStack(t *testing.T) (*Service, *httptest.Server, context.Context) {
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
	if err := store.RunMigrations(ctx, pool); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	repo := NewRepo(pool)
	svc := NewService(repo, pool, events.NewPublisher(nil, pool, "payout-svc"), audit.NewRecorder("payout-svc"))
	h := NewHandler(svc, slog.New(slog.NewTextHandler(io.Discard, nil)))
	mux := http.NewServeMux()
	h.Register(mux, auth.NewDevVerifier().Middleware)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return svc, srv, ctx
}

func request(t *testing.T, srv *httptest.Server, method, path, token, body string) (int, []byte) {
	t.Helper()
	req, err := http.NewRequest(method, srv.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("do request: %v", err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, b
}

func createPayout(t *testing.T, srv *httptest.Server, driverSub string, amount float64) Payout {
	t.Helper()
	code, body := request(t, srv, http.MethodPost, "/payouts", "truckwork-dev-admin",
		`{"driver_id":"`+driverSub+`","amount":`+jsonNum(amount)+`}`)
	if code != http.StatusCreated {
		t.Fatalf("create payout = %d (%s), want 201", code, body)
	}
	var p Payout
	if err := json.Unmarshal(body, &p); err != nil {
		t.Fatalf("decode payout: %v", err)
	}
	return p
}

func jsonNum(f float64) string {
	b, _ := json.Marshal(f)
	return string(b)
}

// Drivers must only ever see their own payouts: the handler rewrites
// the driver_id filter to claims.sub, and an explicit ?driver_id=
// pointing at someone else must be ignored, not honored.
func TestIntegrationDriverListIsScopedToSelf(t *testing.T) {
	_, srv, _ := newStack(t)

	bobPayout := createPayout(t, srv, bobSub, 100)
	joePayout := createPayout(t, srv, joeSub, 200)

	paths := map[string]string{
		"plain list":              "/payouts?limit=500",
		"forged driver_id filter": "/payouts?limit=500&driver_id=" + joeSub,
	}
	for name, path := range paths {
		t.Run(name, func(t *testing.T) {
			code, body := request(t, srv, http.MethodGet, path, bobToken, "")
			if code != http.StatusOK {
				t.Fatalf("driver GET %s = %d (%s), want 200", path, code, body)
			}
			var resp struct {
				Items []Payout `json:"items"`
			}
			if err := json.Unmarshal(body, &resp); err != nil {
				t.Fatalf("decode list: %v", err)
			}
			sawOwn := false
			for _, p := range resp.Items {
				if p.DriverID.String() != bobSub {
					t.Errorf("driver list leaked payout %s belonging to %s", p.ID, p.DriverID)
				}
				if p.ID == bobPayout.ID {
					sawOwn = true
				}
				if p.ID == joePayout.ID {
					t.Errorf("driver list leaked joe's payout %s", p.ID)
				}
			}
			if !sawOwn {
				t.Errorf("driver list did not include bob's own payout %s", bobPayout.ID)
			}
		})
	}
}

// Foreign payouts must be indistinguishable from missing ones (404,
// not 403) so a driver can't enumerate other drivers' payout IDs.
func TestIntegrationDriverGetForeignPayoutIs404(t *testing.T) {
	_, srv, _ := newStack(t)

	joePayout := createPayout(t, srv, joeSub, 75)

	if code, _ := request(t, srv, http.MethodGet, "/payouts/"+joePayout.ID.String(), bobToken, ""); code != http.StatusNotFound {
		t.Errorf("bob GET joe's payout = %d, want 404", code)
	}
	if code, _ := request(t, srv, http.MethodGet, "/payouts/"+joePayout.ID.String(), joeToken, ""); code != http.StatusOK {
		t.Errorf("joe GET own payout = %d, want 200", code)
	}
}

// Walks the full draft→pending→paid machine over HTTP and asserts the
// illegal edges are refused with 409.
func TestIntegrationStatusMachine(t *testing.T) {
	svc, srv, ctx := newStack(t)

	// jobs.completed auto-create lands as a zero-amount draft.
	draft, err := svc.CreateFromJob(ctx, uuid.NewString(), bobSub)
	if err != nil {
		t.Fatalf("CreateFromJob: %v", err)
	}
	if draft.Status != StatusDraft || draft.Amount != 0 {
		t.Fatalf("CreateFromJob = status %q amount %v, want draft/0", draft.Status, draft.Amount)
	}
	id := "/payouts/" + draft.ID.String()

	// draft cannot be paid before an amount is set.
	if code, _ := request(t, srv, http.MethodPost, id+"/pay", "truckwork-dev-admin", ""); code != http.StatusConflict {
		t.Fatalf("pay on draft = %d, want 409", code)
	}

	// negative amounts are refused by the Service.
	if code, _ := request(t, srv, http.MethodPut, id, "truckwork-dev-admin", `{"amount":-1}`); code != http.StatusBadRequest {
		t.Fatalf("set negative amount = %d, want 400", code)
	}

	// SetAmount promotes draft → pending.
	code, body := request(t, srv, http.MethodPut, id, "truckwork-dev-admin", `{"amount":150}`)
	if code != http.StatusOK {
		t.Fatalf("set amount = %d (%s), want 200", code, body)
	}
	var pending Payout
	if err := json.Unmarshal(body, &pending); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if pending.Status != StatusPending || pending.Amount != 150 {
		t.Fatalf("after SetAmount: status %q amount %v, want pending/150", pending.Status, pending.Amount)
	}

	// pending → paid stamps paid_at.
	code, body = request(t, srv, http.MethodPost, id+"/pay", "truckwork-dev-admin", "")
	if code != http.StatusOK {
		t.Fatalf("mark paid = %d (%s), want 200", code, body)
	}
	var paid Payout
	if err := json.Unmarshal(body, &paid); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if paid.Status != StatusPaid || paid.PaidAt == nil {
		t.Fatalf("after MarkPaid: status %q paid_at %v, want paid/non-nil", paid.Status, paid.PaidAt)
	}

	// MarkPaid is idempotent: a second call returns the same paid row.
	if code, _ = request(t, srv, http.MethodPost, id+"/pay", "truckwork-dev-admin", ""); code != http.StatusOK {
		t.Fatalf("second mark paid = %d, want 200 (idempotent)", code)
	}

	// paid rows are immutable.
	if code, _ = request(t, srv, http.MethodPut, id, "truckwork-dev-admin", `{"amount":999}`); code != http.StatusConflict {
		t.Fatalf("set amount on paid = %d, want 409", code)
	}
}

// The payouts.paid event must commit atomically with the status flip —
// exactly one outbox row per payout, even after the idempotent retry
// in the status-machine flow above.
func TestIntegrationMarkPaidEnqueuesOutboxOnce(t *testing.T) {
	svc, srv, ctx := newStack(t)

	p := createPayout(t, srv, bobSub, 80)
	id := "/payouts/" + p.ID.String()
	for i := 0; i < 2; i++ { // second call exercises the idempotent path
		if code, body := request(t, srv, http.MethodPost, id+"/pay", "truckwork-dev-admin", ""); code != http.StatusOK {
			t.Fatalf("mark paid #%d = %d (%s), want 200", i+1, code, body)
		}
	}

	// envelope is BYTEA — decode before substring-matching on the payout id.
	var n int
	err := svc.pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM outbox_events
		WHERE source = 'payout-svc' AND subject = $1
		  AND convert_from(envelope, 'UTF8') LIKE '%'||$2||'%'`,
		events.SubjectPayoutPaid, p.ID.String(),
	).Scan(&n)
	if err != nil {
		t.Fatalf("count outbox rows: %v", err)
	}
	if n != 1 {
		t.Errorf("outbox rows for payout %s = %d, want exactly 1", p.ID, n)
	}
}

// One payout per job, no matter how many times jobs.completed is
// redelivered — the UNIQUE(job_id) constraint is the dedupe layer.
func TestIntegrationCreateFromJobIsIdempotent(t *testing.T) {
	svc, _, ctx := newStack(t)

	jobID := uuid.NewString()
	if _, err := svc.CreateFromJob(ctx, jobID, bobSub); err != nil {
		t.Fatalf("first CreateFromJob: %v", err)
	}
	if _, err := svc.CreateFromJob(ctx, jobID, bobSub); !errors.Is(err, ErrAlreadyExists) {
		t.Fatalf("second CreateFromJob err = %v, want ErrAlreadyExists", err)
	}
}

// envelope wraps a payload the way the JOBS-stream producers do, so
// the consumer apply funcs can be driven without NATS.
func envelope(t *testing.T, subject string, payload any) []byte {
	t.Helper()
	data, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	b, err := json.Marshal(events.Envelope{
		ID:     uuid.NewString(),
		Type:   subject,
		Source: "dispatch-svc",
		Time:   time.Now().UTC(),
		Data:   data,
	})
	if err != nil {
		t.Fatalf("marshal envelope: %v", err)
	}
	return b
}

// Manual POST /payouts must name the job's actual assigned driver:
// the projection (fed by jobs.assigned) is the source of truth, and a
// duplicate job_id is a clean 409, not a unique-constraint 500.
func TestIntegrationManualCreateCrossChecksJob(t *testing.T) {
	svc, srv, ctx := newStack(t)
	consumer := NewConsumer(nil, svc, slog.New(slog.NewTextHandler(io.Discard, nil)))

	jobID := uuid.New() // assigned to Bob via the projection
	assigned := envelope(t, events.SubjectJobAssigned, events.JobAssigned{
		JobID: jobID.String(), DriverID: bobSub,
	})
	if err := consumer.applyJobAssigned(ctx, assigned); err != nil {
		t.Fatalf("applyJobAssigned: %v", err)
	}

	post := func(driverSub, jobField string) (int, []byte) {
		t.Helper()
		body := `{"driver_id":"` + driverSub + `","amount":50` + jobField + `}`
		return request(t, srv, http.MethodPost, "/payouts", "truckwork-dev-admin", body)
	}
	withJob := `,"job_id":"` + jobID.String() + `"`

	if code, body := post(joeSub, withJob); code != http.StatusBadRequest {
		t.Errorf("create for wrong driver = %d (%s), want 400", code, body)
	}
	if code, body := post(bobSub, `,"job_id":"`+uuid.NewString()+`"`); code != http.StatusBadRequest {
		t.Errorf("create for unknown job = %d (%s), want 400", code, body)
	}
	if code, body := post(bobSub, withJob); code != http.StatusCreated {
		t.Fatalf("create for assigned driver = %d (%s), want 201", code, body)
	}
	if code, body := post(bobSub, withJob); code != http.StatusConflict {
		t.Errorf("duplicate job payout = %d (%s), want 409", code, body)
	}
	// Ad-hoc, job-less payouts (bonuses) skip the cross-check entirely.
	if code, body := post(joeSub, ""); code != http.StatusCreated {
		t.Errorf("job-less payout = %d (%s), want 201", code, body)
	}
}

// jobs.completed also feeds the projection, so manual top-ups for a
// completed job validate even if the jobs.assigned event was missed.
func TestIntegrationCompletedEventFeedsProjection(t *testing.T) {
	svc, _, ctx := newStack(t)
	consumer := NewConsumer(nil, svc, slog.New(slog.NewTextHandler(io.Discard, nil)))

	jobID := uuid.New()
	completed := envelope(t, events.SubjectJobCompleted, events.JobCompleted{
		JobID: jobID.String(), CustomerID: uuid.NewString(), DriverID: bobSub,
	})
	if err := consumer.applyJobCompleted(ctx, completed); err != nil {
		t.Fatalf("applyJobCompleted: %v", err)
	}

	driverID, err := svc.repo.GetJobDriver(ctx, jobID)
	if err != nil {
		t.Fatalf("GetJobDriver: %v", err)
	}
	if driverID.String() != bobSub {
		t.Errorf("projected driver = %s, want %s", driverID, bobSub)
	}
}
