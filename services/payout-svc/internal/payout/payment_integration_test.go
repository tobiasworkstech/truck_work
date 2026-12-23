//go:build integration

// Money safety of payouts paid through a provider. Run with TEST_DATABASE_DSN
// set; skipped otherwise.
package payout

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/tobiasworkstech/truck_work/pkg/audit"
	"github.com/tobiasworkstech/truck_work/pkg/auth"
	"github.com/tobiasworkstech/truck_work/pkg/events"
	"github.com/tobiasworkstech/truck_work/pkg/payments"
	"github.com/tobiasworkstech/truck_work/pkg/payments/paymentstest"
	"github.com/tobiasworkstech/truck_work/pkg/pg"
	"github.com/tobiasworkstech/truck_work/services/payout-svc/internal/store"
)

const (
	whSecret = "test-webhook-secret"
	admin    = "truckwork-dev-admin"
)

type payStack struct {
	t    *testing.T
	ctx  context.Context
	pool *pgxpool.Pool
	svc  *Service
	bank *paymentstest.Fake
	eng  *payments.Engine
	srv  *httptest.Server
}

// The poll interval is an hour, so nothing is due unless a test says so.
func newPayStack(t *testing.T) *payStack {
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
	s := &payStack{t: t, ctx: ctx, pool: pool, bank: paymentstest.New()}
	s.restart()
	return s
}

// restart builds a new service on the same database and bank.
func (s *payStack) restart() {
	pub := events.NewPublisher(nil, s.pool, "payout-svc")
	rec := audit.NewRecorder("payout-svc")
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	s.svc = NewService(NewRepo(s.pool), s.pool, pub, rec)
	s.eng = payments.NewEngine(PaymentOptions(payments.Config{PollInterval: time.Hour, WebhookSecret: whSecret}),
		s.pool, s.bank, NewPaymentSubject(s.svc), pub, rec, log)
	mux := http.NewServeMux()
	NewHandler(s.svc, log).UsePayments(s.eng).Register(mux, auth.NewDevVerifier().Middleware)
	s.srv = httptest.NewServer(mux)
	s.t.Cleanup(s.srv.Close)
}

func (s *payStack) payout(driver string, amount float64) Payout {
	s.t.Helper()
	return createPayout(s.t, s.srv, driver, amount)
}

func (s *payStack) pay(id uuid.UUID, key string) (int, Payout) {
	s.t.Helper()
	req, _ := http.NewRequest(http.MethodPost, s.srv.URL+"/payouts/"+id.String()+"/pay", nil)
	req.Header.Set("Authorization", "Bearer "+admin)
	if key != "" {
		req.Header.Set("Idempotency-Key", key)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		s.t.Error(err)
		return 0, Payout{}
	}
	defer resp.Body.Close()
	var p Payout
	_ = json.NewDecoder(resp.Body).Decode(&p)
	return resp.StatusCode, p
}

func (s *payStack) get(id uuid.UUID, token string) (int, Payout) {
	s.t.Helper()
	code, body := request(s.t, s.srv, http.MethodGet, "/payouts/"+id.String(), token, "")
	var p Payout
	_ = json.Unmarshal(body, &p)
	return code, p
}

func (s *payStack) status(id uuid.UUID) string {
	s.t.Helper()
	_, p := s.get(id, admin)
	return p.Status
}

func (s *payStack) webhook(eventID string, t payments.Transfer) int {
	s.t.Helper()
	body, _ := json.Marshal(map[string]any{"event_id": eventID, "type": "transfer." + t.State, "transfer": t})
	req, _ := http.NewRequest(http.MethodPost, s.srv.URL+"/internal/bank/webhook", bytes.NewReader(body))
	req.Header.Set(payments.SignatureHeader, payments.Sign(whSecret, time.Now(), body))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		s.t.Error(err)
		return 0
	}
	resp.Body.Close()
	return resp.StatusCode
}

// due makes one payout's attempts ready for the poller and runs it.
func (s *payStack) reconcile(id uuid.UUID) {
	s.t.Helper()
	if _, err := s.pool.Exec(s.ctx, `UPDATE payout_payments SET next_check_at = now() - interval '1 second' WHERE subject_id = $1`, id); err != nil {
		s.t.Fatal(err)
	}
	if err := s.eng.Reconcile(s.ctx); err != nil {
		s.t.Fatal(err)
	}
}

func (s *payStack) published(subject, field, id string) int {
	s.t.Helper()
	var n int
	if err := s.pool.QueryRow(s.ctx, `SELECT count(*) FROM outbox_events
		WHERE subject = $1 AND convert_from(envelope,'UTF8')::jsonb->'data'->>$2 = $3`, subject, field, id).Scan(&n); err != nil {
		s.t.Fatal(err)
	}
	return n
}

func (s *payStack) paidEvents(id uuid.UUID) int {
	return s.published(events.SubjectPayoutPaid, "payout_id", id.String())
}

func (s *payStack) transfersFor(id uuid.UUID) []payments.Transfer {
	var out []payments.Transfer
	for _, t := range s.bank.All() {
		if strings.HasPrefix(t.Reference, "payout:"+id.String()+":") {
			out = append(out, t)
		}
	}
	return out
}

func (s *payStack) one(id uuid.UUID) payments.Transfer {
	s.t.Helper()
	all := s.transfersFor(id)
	if len(all) != 1 {
		s.t.Fatalf("transfers = %+v, want exactly one", all)
	}
	return all[0]
}

func TestIntegrationPayoutConcurrentPayMovesMoneyOnce(t *testing.T) {
	s := newPayStack(t)
	p := s.payout(bobSub, 0.1+0.2)
	var mu sync.Mutex
	codes := map[int]int{}
	var wg sync.WaitGroup
	for range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			code, _ := s.pay(p.ID, "")
			mu.Lock()
			codes[code]++
			mu.Unlock()
		}()
	}
	wg.Wait()
	if codes[202] != 1 || codes[200] != 19 {
		t.Fatalf("codes = %v, want one 202 and 19 200s", codes)
	}
	tr := s.one(p.ID)
	if tr.Amount != 30 || len(s.bank.Keys()) != 1 {
		t.Fatalf("amount %d, keys %v", tr.Amount, s.bank.Keys())
	}
	if got := s.status(p.ID); got != "processing" || s.paidEvents(p.ID) != 0 {
		t.Fatalf("status %s, events %d", got, s.paidEvents(p.ID))
	}

	// The same settlement, many times over and under different event ids.
	settled := s.bank.Set(tr.ID, payments.TransferSettled, "")
	for i := range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if code := s.webhook(fmt.Sprintf("evt-%s-%d", p.ID, i%4), settled); code != 200 {
				t.Errorf("webhook = %d", code)
			}
		}()
	}
	wg.Wait()
	s.reconcile(p.ID)
	code, again := s.pay(p.ID, "")
	if code != 200 || again.Status != "paid" || again.PaidAt == nil || again.Payable || again.Payment == nil || again.Payment.State != "settled" {
		t.Fatalf("after settle: %d %+v", code, again)
	}
	if n := s.paidEvents(p.ID); n != 1 {
		t.Fatalf("payouts.paid published %d times, want 1", n)
	}
	if _, err := s.svc.SetAmount(s.ctx, p.ID, 5); !errors.Is(err, ErrInvalidStatus) {
		t.Errorf("amount of a paid payout changed: %v", err)
	}
}

// Nothing is held in the database while the bank is called, and a webhook that
// beats the response is not lost.
func TestIntegrationPayoutNoTransactionAcrossTheBankCall(t *testing.T) {
	s := newPayStack(t)
	p := s.payout(bobSub, 40)
	var ran bool
	s.bank.During = func(tr payments.Transfer) {
		ran = true
		if n := s.pool.Stat().AcquiredConns(); n != 0 {
			t.Errorf("%d database connections held during the bank call", n)
		}
		for _, q := range []string{
			`SELECT 1 FROM payouts WHERE id = $1 FOR UPDATE NOWAIT`,
			`SELECT 1 FROM payout_payments WHERE subject_id = $1 FOR UPDATE NOWAIT`,
		} {
			if _, err := s.pool.Exec(s.ctx, q, p.ID); err != nil {
				t.Errorf("row locked during the bank call: %v", err)
			}
		}
		if _, err := s.svc.SetAmount(s.ctx, p.ID, 99); !errors.Is(err, ErrInvalidStatus) {
			t.Errorf("amount changed while processing: %v", err)
		}
		if code := s.webhook("early-"+tr.ID, s.bank.Set(tr.ID, payments.TransferSettled, "")); code != 200 {
			t.Errorf("early webhook = %d", code)
		}
	}
	code, got := s.pay(p.ID, "")
	if !ran || code != 202 || got.Status != "paid" || s.paidEvents(p.ID) != 1 {
		t.Fatalf("ran=%v code=%d status=%s events=%d", ran, code, got.Status, s.paidEvents(p.ID))
	}
}

func TestIntegrationPayoutLostResponseAndRestart(t *testing.T) {
	s := newPayStack(t)

	// The bank made the transfer but the answer never came back.
	lost := s.payout(bobSub, 10)
	s.bank.Lost = errors.New("connection reset")
	if code, got := s.pay(lost.ID, ""); code != 202 || got.Status != "processing" || got.Payment.FailureCode != "" {
		t.Fatalf("lost response: %d %+v", code, got)
	}
	s.bank.Lost = nil
	s.restart()
	s.reconcile(lost.ID)
	tr := s.one(lost.ID)
	s.bank.Set(tr.ID, payments.TransferSettled, "")
	s.reconcile(lost.ID)
	s.reconcile(lost.ID)
	if s.status(lost.ID) != "paid" || s.paidEvents(lost.ID) != 1 || len(s.transfersFor(lost.ID)) != 1 {
		t.Fatalf("status %s, events %d", s.status(lost.ID), s.paidEvents(lost.ID))
	}

	// The service died between recording the intent and calling the bank.
	intent := s.payout(bobSub, 20)
	if _, created, err := s.eng.Start(s.ctx, intent.ID, "", nil); err != nil || !created {
		t.Fatalf("start: %v", err)
	}
	s.restart()
	if code, _ := s.pay(intent.ID, ""); code != 200 || len(s.transfersFor(intent.ID)) != 0 {
		t.Fatalf("repeat after restart = %d", code)
	}
	s.reconcile(intent.ID)
	s.reconcile(intent.ID)
	s.one(intent.ID)

	// The bank is unreachable: never reported as failed, then sent once.
	down := s.payout(bobSub, 30)
	s.bank.Down = errors.New("connection refused")
	if code, got := s.pay(down.ID, ""); code != 202 || got.Status != "processing" {
		t.Fatalf("bank down: %d %s", code, got.Status)
	}
	s.reconcile(down.ID)
	if got := s.status(down.ID); got != "processing" {
		t.Fatalf("bank down, after a poll: %s", got)
	}
	s.bank.Down = nil
	before := len(s.bank.Keys())
	s.reconcile(down.ID)
	s.one(down.ID)
	if keys := s.bank.Keys()[before:]; len(keys) != 1 || !strings.HasPrefix(keys[0], "payout-") {
		t.Fatalf("keys = %v", keys)
	}
}

func TestIntegrationPayoutFailureRetryAndKeys(t *testing.T) {
	s := newPayStack(t)
	p := s.payout(bobSub, 50)
	s.bank.State, s.bank.FailureCode = payments.TransferFailed, payments.FailInsufficient
	code, got := s.pay(p.ID, "tap-1")
	if code != 202 || got.Status != "pending" || !got.Payable || got.Payment.FailureCode != "insufficient_funds" {
		t.Fatalf("failure: %d %+v %+v", code, got, got.Payment)
	}
	if _, drv := s.get(p.ID, bobToken); drv.Status != "pending" || drv.Payment != nil || drv.Payable {
		t.Fatalf("driver sees %+v %+v", drv, drv.Payment)
	}
	// The same request again is not a new attempt.
	if code, _ := s.pay(p.ID, "tap-1"); code != 200 || len(s.transfersFor(p.ID)) != 1 {
		t.Fatalf("replayed request: %d", code)
	}
	s.bank.State, s.bank.FailureCode = "", ""
	if code, got := s.pay(p.ID, "tap-2"); code != 202 || got.Status != "processing" {
		t.Fatalf("retry: %d %s", code, got.Status)
	}
	keys := s.bank.Keys()
	if len(keys) != 2 || keys[0] == keys[1] {
		t.Fatalf("a new attempt needs a new key: %v", keys)
	}
	_, body := request(t, s.srv, http.MethodGet, "/payouts/"+p.ID.String()+"/payments", admin, "")
	var list struct {
		Items []payments.Attempt `json:"payments"`
	}
	if err := json.Unmarshal(body, &list); err != nil || len(list.Items) != 2 ||
		list.Items[0].State != "processing" || list.Items[1].State != "failed" || list.Items[0].AmountCents != 5000 {
		t.Fatalf("attempts = %s", body)
	}

	// A refused request is the bank saying no.
	refused := s.payout(bobSub, 5)
	s.bank.State = ""
	s.bank.Lost = fmt.Errorf("%w: bank returned 400", payments.ErrRejected)
	_, got = s.pay(refused.ID, "")
	s.bank.Lost = nil
	if got.Status != "pending" || got.Payment == nil || got.Payment.FailureCode != "provider_unavailable" {
		t.Fatalf("refused: %+v %+v", got, got.Payment)
	}
}

func TestIntegrationPayoutReturnsInAnyOrder(t *testing.T) {
	s := newPayStack(t)

	p := s.payout(bobSub, 60)
	s.pay(p.ID, "")
	tr := s.one(p.ID)
	settled := s.bank.Set(tr.ID, payments.TransferSettled, "")
	if s.webhook("s-"+tr.ID, settled) != 200 {
		t.Fatal("settle")
	}
	// The return's webhook never arrives: the poller finds it.
	s.bank.Set(tr.ID, payments.TransferReturned, "")
	s.reconcile(p.ID)
	_, got := s.get(p.ID, admin)
	if got.Status != "payment_returned" || got.PaidAt != nil || !got.Payable || got.Payment.FailureCode != "returned" {
		t.Fatalf("returned: %+v %+v", got, got.Payment)
	}
	if _, drv := s.get(p.ID, bobToken); drv.Status != "pending" || drv.Payment != nil {
		t.Fatalf("driver sees %+v", drv)
	}
	for _, c := range []struct {
		token, status string
		want          bool
	}{
		{admin, "payment_returned", true}, {admin, "pending", false},
		{bobToken, "payment_returned", false}, {bobToken, "pending", true},
	} {
		_, body := request(t, s.srv, http.MethodGet, "/payouts?limit=500&status="+c.status, c.token, "")
		if got := strings.Contains(string(body), p.ID.String()); got != c.want {
			t.Errorf("%s status=%s lists it: %v", c.token, c.status, got)
		}
	}
	if n := s.published(events.SubjectPaymentReturned, "subject_id", p.ID.String()); n != 1 {
		t.Fatalf("payments.returned = %d", n)
	}
	// A late duplicate of "settled" changes nothing.
	s.webhook("s2-"+tr.ID, settled)
	if s.status(p.ID) != "payment_returned" || s.paidEvents(p.ID) != 1 {
		t.Fatal("a late settle message revived a returned payment")
	}
	if _, err := s.svc.SetAmount(s.ctx, p.ID, 61); !errors.Is(err, ErrInvalidStatus) {
		t.Fatalf("amount editable before reopen: %v", err)
	}
	code, _ := request(t, s.srv, http.MethodPost, "/payouts/"+p.ID.String()+"/reopen", admin, "")
	if code != 200 || s.status(p.ID) != "pending" {
		t.Fatalf("reopen: %d %s", code, s.status(p.ID))
	}
	if code, _ := request(t, s.srv, http.MethodPost, "/payouts/"+p.ID.String()+"/reopen", admin, ""); code != 409 {
		t.Fatalf("second reopen = %d", code)
	}
	if _, err := s.svc.SetAmount(s.ctx, p.ID, 61); err != nil {
		t.Fatal(err)
	}
	if code, got := s.pay(p.ID, ""); code != 202 || got.Status != "processing" {
		t.Fatalf("pay again: %d %s", code, got.Status)
	}
	if all := s.transfersFor(p.ID); len(all) != 2 {
		t.Fatalf("transfers = %d", len(all))
	}

	// "returned" overtakes "settled".
	q := s.payout(bobSub, 70)
	s.pay(q.ID, "")
	tr = s.one(q.ID)
	settled = tr
	settled.State = payments.TransferSettled
	s.webhook("r-"+tr.ID, s.bank.Set(tr.ID, payments.TransferReturned, ""))
	s.webhook("s-"+tr.ID, settled)
	if s.status(q.ID) != "payment_returned" || s.paidEvents(q.ID) != 0 {
		t.Fatalf("status %s, paid events %d", s.status(q.ID), s.paidEvents(q.ID))
	}
	// Returned payments can be paid again without reopening.
	if code, _ := s.pay(q.ID, ""); code != 202 {
		t.Fatalf("pay a returned payout = %d", code)
	}
}

func TestIntegrationPayoutForeignAndMismatchedWebhooks(t *testing.T) {
	s := newPayStack(t)
	p := s.payout(bobSub, 80)
	s.pay(p.ID, "")
	tr := s.one(p.ID)
	tr.State = payments.TransferSettled
	bad := tr
	bad.Amount = 1
	other := tr
	other.ID = "trf_someone_else"
	invoice := tr
	invoice.Reference = strings.Replace(tr.Reference, "payout:", "invoice:", 1)
	unknown := tr
	unknown.Reference = payments.Reference("payout", uuid.New(), uuid.New())
	for name, x := range map[string]payments.Transfer{"amount": bad, "id": other, "invoice": invoice, "unknown": unknown} {
		if code := s.webhook(name+"-"+p.ID.String(), x); code != 200 {
			t.Errorf("%s webhook = %d", name, code)
		}
	}
	if s.status(p.ID) != "processing" {
		t.Fatalf("status = %s", s.status(p.ID))
	}
}

// A job can change driver while a payout for it exists.
func TestIntegrationPayoutReassignment(t *testing.T) {
	s := newPayStack(t)
	consumer := &Consumer{svc: s.svc, log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	bob, joe := uuid.MustParse(bobSub), uuid.MustParse(joeSub)
	forJob := func(job uuid.UUID) Payout {
		t.Helper()
		if _, err := s.svc.repo.UpsertJobDriver(s.ctx, job, bob, 1); err != nil {
			t.Fatal(err)
		}
		p, err := s.svc.Create(s.ctx, CreateInput{DriverID: bobSub, JobID: &job, Amount: 90})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	completeByJoe := func(job uuid.UUID) {
		t.Helper()
		if err := s.svc.repo.ReleaseJobDriver(s.ctx, job, bob, 2); err != nil {
			t.Fatal(err)
		}
		data, _ := json.Marshal(events.JobCompleted{JobID: job.String(), DriverID: joe.String(), Seq: 3})
		env, _ := json.Marshal(events.Envelope{ID: uuid.NewString(), Data: data})
		if err := consumer.applyJobCompleted(s.ctx, env); err != nil {
			t.Fatal(err)
		}
	}

	// Taken from the driver before payment: it cannot be paid to them.
	job := uuid.New()
	p := forJob(job)
	if err := s.svc.repo.ReleaseJobDriver(s.ctx, job, bob, 2); err != nil {
		t.Fatal(err)
	}
	if code, _ := s.pay(p.ID, ""); code != 409 || len(s.transfersFor(p.ID)) != 0 {
		t.Fatalf("paid a removed driver: %d", code)
	}

	// Payments started before a job had to be completed: put one under way.
	payEarly := func(job, id uuid.UUID) {
		t.Helper()
		s.exec(`UPDATE payout_job_drivers SET completed = true WHERE job_id = $1`, job)
		if code, _ := s.pay(id, ""); code != 202 {
			t.Fatalf("pay = %d", code)
		}
		s.exec(`UPDATE payout_job_drivers SET completed = false WHERE job_id = $1`, job)
	}

	// Under way, then the job is completed by another driver, then it fails:
	// only then does the payout move.
	job = uuid.New()
	p = forJob(job)
	payEarly(job, p.ID)
	completeByJoe(job)
	if _, got := s.get(p.ID, admin); got.DriverID != bob || got.Status != "processing" {
		t.Fatalf("a processing payout moved: %+v", got)
	}
	if code, _ := s.get(p.ID, bobToken); code != 200 {
		t.Fatalf("driver being paid cannot see it: %d", code)
	}
	tr := s.one(p.ID)
	s.webhook("f-"+tr.ID, s.bank.Set(tr.ID, payments.TransferFailed, payments.FailFrozen))
	if _, got := s.get(p.ID, admin); got.DriverID != joe || got.Status != "draft" || got.Payable {
		t.Fatalf("after failure: %+v", got)
	}

	// The same, but it settles: it stays with the driver who was paid.
	job = uuid.New()
	p = forJob(job)
	payEarly(job, p.ID)
	completeByJoe(job)
	tr = s.one(p.ID)
	s.webhook("ok-"+tr.ID, s.bank.Set(tr.ID, payments.TransferSettled, ""))
	if _, got := s.get(p.ID, admin); got.DriverID != bob || got.Status != "paid" {
		t.Fatalf("after settle: %+v", got)
	}

	// Returned and reopened: it goes to the driver who completed the job.
	s.webhook("back-"+tr.ID, s.bank.Set(tr.ID, payments.TransferReturned, ""))
	if code, _ := s.pay(p.ID, ""); code != 409 {
		t.Fatalf("paid a returned payout to the removed driver: %d", code)
	}
	if code, body := request(t, s.srv, http.MethodPost, "/payouts/"+p.ID.String()+"/reopen", admin, ""); code != 200 {
		t.Fatalf("reopen: %d %s", code, body)
	}
	if _, got := s.get(p.ID, admin); got.DriverID != joe || got.Status != "draft" {
		t.Fatalf("after reopen: %+v", got)
	}
}

func (s *payStack) payExpecting(id uuid.UUID, body string) (int, string) {
	s.t.Helper()
	code, b := request(s.t, s.srv, http.MethodPost, "/payouts/"+id.String()+"/pay", admin, body)
	return code, string(b)
}

func TestIntegrationPayoutConfirmedAmount(t *testing.T) {
	s := newPayStack(t)
	p := s.payout(bobSub, 100)
	for _, body := range []string{`{"expected_amount_cents":9999}`, `{"expected_amount_cents":0}`} {
		if code, got := s.payExpecting(p.ID, body); code != 409 || got != `{"error":"amount_changed"}` {
			t.Fatalf("%s: %d %s", body, code, got)
		}
	}
	if code, _ := s.payExpecting(p.ID, `{"amount":100}`); code != 400 {
		t.Fatalf("unknown field = %d", code)
	}
	if s.status(p.ID) != "pending" || len(s.transfersFor(p.ID)) != 0 {
		t.Fatal("a refused request started something")
	}
	if code, got := s.payExpecting(p.ID, `{"expected_amount_cents":10000}`); code != 202 {
		t.Fatalf("matching amount: %d %s", code, got)
	}

	// Each attempt has its own updated_at, and lists carry the payment.
	first := s.listed(p.ID)
	tr := s.one(p.ID)
	s.webhook("f-"+tr.ID, s.bank.Set(tr.ID, payments.TransferFailed, payments.FailInsufficient))
	failed := s.listed(p.ID)
	if !failed.Payable || failed.Payment == nil || failed.Payment.State != "failed" || !failed.Payment.UpdatedAt.After(first.Payment.UpdatedAt) {
		t.Fatalf("list after failure: %+v %+v", failed, failed.Payment)
	}
	s.pay(p.ID, "")
	second := s.listed(p.ID)
	if second.Payable || second.Payment.State != "processing" || !second.Payment.UpdatedAt.After(failed.Payment.UpdatedAt) {
		t.Fatalf("list after retry: %+v %+v", second, second.Payment)
	}

	// An edit racing a payment: one wins, and the money matches what was
	// confirmed or nothing moves.
	for i := range 15 {
		q := s.payout(bobSub, 100)
		var wg sync.WaitGroup
		var code int
		var editErr error
		wg.Add(2)
		go func() {
			defer wg.Done()
			code, _ = s.payExpecting(q.ID, `{"expected_amount_cents":10000}`)
		}()
		go func() {
			defer wg.Done()
			_, editErr = s.svc.SetAmount(s.ctx, q.ID, 200)
		}()
		wg.Wait()
		transfers := s.transfersFor(q.ID)
		switch code {
		case 202:
			if !errors.Is(editErr, ErrInvalidStatus) || len(transfers) != 1 || transfers[0].Amount != 10000 {
				t.Fatalf("round %d, pay won: %v %+v", i, editErr, transfers)
			}
		case 409:
			if editErr != nil || len(transfers) != 0 || s.status(q.ID) != "pending" {
				t.Fatalf("round %d, edit won: %v %+v", i, editErr, transfers)
			}
		default:
			t.Fatalf("round %d: %d %v", i, code, editErr)
		}
	}
}

func (s *payStack) listed(id uuid.UUID) Payout {
	s.t.Helper()
	_, body := request(s.t, s.srv, http.MethodGet, "/payouts?limit=500", admin, "")
	var page struct {
		Items []Payout `json:"items"`
	}
	if err := json.Unmarshal(body, &page); err != nil {
		s.t.Fatal(err)
	}
	for _, p := range page.Items {
		if p.ID == id {
			return p
		}
	}
	s.t.Fatalf("payout %s not listed", id)
	return Payout{}
}

// Without a provider nothing changes, except that a stale confirmed amount is
// refused.
func TestIntegrationPayoutWithoutProvider(t *testing.T) {
	_, srv, _ := newStack(t)
	p := createPayout(t, srv, bobSub, 25)
	path := "/payouts/" + p.ID.String()
	if code, body := request(t, srv, http.MethodPost, path+"/pay", admin, `{"expected_amount_cents":1}`); code != 409 || string(body) != `{"error":"amount_changed"}` {
		t.Fatalf("stale amount: %d %s", code, body)
	}
	for range 2 {
		code, body := request(t, srv, http.MethodPost, path+"/pay", admin, "")
		var got map[string]any
		if err := json.Unmarshal(body, &got); err != nil || code != 200 || got["status"] != "paid" || got["payable"] != false || got["payment"] != nil {
			t.Fatalf("pay = %d %s", code, body)
		}
	}
	if code, body := request(t, srv, http.MethodGet, path+"/payments", admin, ""); code != 200 || string(body) != "{\"payments\":[]}\n" {
		t.Fatalf("payments = %d %s", code, body)
	}
}

func (s *payStack) exec(sql string, args ...any) {
	s.t.Helper()
	if _, err := s.pool.Exec(s.ctx, sql, args...); err != nil {
		s.t.Fatal(err)
	}
}

// Money for a job that can still be reassigned would leave the driver who
// completes it with nothing.
func TestIntegrationPayoutOnlyAfterCompletion(t *testing.T) {
	s := newPayStack(t)
	consumer := &Consumer{svc: s.svc, log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	bob := uuid.MustParse(bobSub)
	job := uuid.New()
	assigned := envelope(t, events.SubjectJobAssigned, events.JobAssigned{JobID: job.String(), DriverID: bobSub, Seq: 1})
	completed := envelope(t, events.SubjectJobCompleted, events.JobCompleted{JobID: job.String(), DriverID: bobSub, Seq: 1})
	if err := consumer.applyJobAssigned(s.ctx, assigned); err != nil {
		t.Fatal(err)
	}
	p, err := s.svc.Create(s.ctx, CreateInput{DriverID: bobSub, JobID: &job, Amount: 40})
	if err != nil {
		t.Fatal(err)
	}

	if _, got := s.get(p.ID, admin); got.Payable || !got.AwaitingCompletion {
		t.Fatalf("before completion: %+v", got)
	}
	if _, got := s.get(p.ID, bobToken); got.AwaitingCompletion {
		t.Fatal("drivers are not told why")
	}
	code, body := request(t, s.srv, http.MethodPost, "/payouts/"+p.ID.String()+"/pay", admin, "")
	if code != 409 || !strings.Contains(string(body), "not completed") {
		t.Fatalf("pay = %d %s", code, body)
	}
	if s.status(p.ID) != "pending" || len(s.transfersFor(p.ID)) != 0 {
		t.Fatal("a refused payment started something")
	}

	if err := consumer.applyJobCompleted(s.ctx, completed); err != nil {
		t.Fatal(err)
	}
	// A redelivered assignment does not undo the completion.
	if err := consumer.applyJobAssigned(s.ctx, assigned); err != nil {
		t.Fatal(err)
	}
	if _, got := s.get(p.ID, admin); !got.Payable || got.AwaitingCompletion || got.DriverID != bob {
		t.Fatalf("after completion: %+v", got)
	}
	if code, _ := s.pay(p.ID, ""); code != 202 {
		t.Fatalf("pay after completion = %d", code)
	}
}

// Jobs completed before completion was recorded stay payable.
func TestIntegrationPayoutCompletedBeforeUpgrade(t *testing.T) {
	s := newPayStack(t)
	consumer := &Consumer{svc: s.svc, log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	bob := uuid.MustParse(bobSub)

	drafted := func() (uuid.UUID, Payout) {
		t.Helper()
		job := uuid.New()
		p, err := s.svc.CreateFromJob(s.ctx, job.String(), bobSub)
		if err != nil {
			t.Fatal(err)
		}
		return job, p
	}
	// Drafted by the completion, with no projection row at all.
	_, stillDraft := drafted()
	// Drafted by the completion, then the amount was set.
	job, priced := drafted()
	if _, err := s.svc.repo.UpsertJobDriver(s.ctx, job, bob, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := s.svc.SetAmount(s.ctx, priced.ID, 30); err != nil {
		t.Fatal(err)
	}
	// Entered by hand for a job under way: not evidence of completion.
	open := uuid.New()
	if _, err := s.svc.repo.UpsertJobDriver(s.ctx, open, bob, 0); err != nil {
		t.Fatal(err)
	}
	byHand, err := s.svc.Create(s.ctx, CreateInput{DriverID: bobSub, JobID: &open, Amount: 30})
	if err != nil {
		t.Fatal(err)
	}

	migration, err := os.ReadFile("../store/migrations/0009_payout_completed_backfill.sql")
	if err != nil {
		t.Fatal(err)
	}
	s.exec(string(migration))

	if _, err := s.svc.SetAmount(s.ctx, stillDraft.ID, 30); err != nil {
		t.Fatal(err)
	}
	for name, p := range map[string]Payout{"draft": stillDraft, "priced": priced} {
		if code, _ := s.pay(p.ID, ""); code != 202 {
			t.Fatalf("%s: pay = %d, want 202", name, code)
		}
	}
	if code, _ := s.pay(byHand.ID, ""); code != 409 {
		t.Fatalf("open job: pay = %d, want 409", code)
	}
	// Its completion, read again from the stream, settles it.
	done := envelope(t, events.SubjectJobCompleted, events.JobCompleted{JobID: open.String(), DriverID: bobSub})
	if err := consumer.applyCompletionMark(s.ctx, done); err != nil {
		t.Fatal(err)
	}
	if code, _ := s.pay(byHand.ID, ""); code != 202 {
		t.Fatalf("after the replayed completion: pay = %d", code)
	}
}
