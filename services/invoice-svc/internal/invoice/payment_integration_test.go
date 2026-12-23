//go:build integration

// Money safety of invoices paid through a provider. Run with TEST_DATABASE_DSN
// set; skipped otherwise.
package invoice

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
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
	"github.com/tobiasworkstech/truck_work/services/invoice-svc/internal/store"
)

const (
	whSecret = "test-webhook-secret"
	admin    = "truckwork-dev-admin"
	customer = "truckwork-dev-customer"
	ownerID  = "11111111-1111-1111-1111-111111111111"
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

// newPayStack builds the service; with provider false payments are off.
func newPayStack(t *testing.T, provider bool) *payStack {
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
	pub := events.NewPublisher(nil, pool, "invoice-svc")
	rec := audit.NewRecorder("invoice-svc")
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	s := &payStack{t: t, ctx: ctx, pool: pool, bank: paymentstest.New()}
	s.svc = NewService(NewRepo(pool), pool, pub, rec)
	var p payments.Provider
	if provider {
		p = s.bank
	}
	s.eng = payments.NewEngine(PaymentOptions(payments.Config{PollInterval: time.Hour, WebhookSecret: whSecret}),
		pool, p, NewPaymentSubject(s.svc), pub, rec, log)
	mux := http.NewServeMux()
	NewHandler(s.svc, nil, nil, log).UsePayments(s.eng).Register(mux, auth.NewDevVerifier().Middleware)
	s.srv = httptest.NewServer(mux)
	t.Cleanup(s.srv.Close)
	return s
}

func (s *payStack) invoice(customerID string, amount float64) Invoice {
	s.t.Helper()
	inv, err := s.svc.Create(s.ctx, CreateInput{CustomerID: &customerID, Amount: amount})
	if err != nil {
		s.t.Fatal(err)
	}
	return inv
}

func (s *payStack) do(method, path, token, body string) (int, string) {
	s.t.Helper()
	req, _ := http.NewRequest(method, s.srv.URL+path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		s.t.Error(err)
		return 0, ""
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func (s *payStack) pay(id uuid.UUID, token, body string) (int, string) {
	s.t.Helper()
	return s.do(http.MethodPost, "/invoices/"+id.String()+"/pay", token, body)
}

func (s *payStack) get(id uuid.UUID, token string) Invoice {
	s.t.Helper()
	_, body := s.do(http.MethodGet, "/invoices/"+id.String(), token, "")
	var inv Invoice
	if err := json.Unmarshal([]byte(body), &inv); err != nil {
		s.t.Fatalf("get: %s", body)
	}
	return inv
}

func (s *payStack) webhook(eventID string, t payments.Transfer) {
	s.t.Helper()
	body, _ := json.Marshal(map[string]any{"event_id": eventID, "type": "transfer." + t.State, "transfer": t})
	req, _ := http.NewRequest(http.MethodPost, s.srv.URL+"/internal/bank/webhook", bytes.NewReader(body))
	req.Header.Set(payments.SignatureHeader, payments.Sign(whSecret, time.Now(), body))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		s.t.Error(err)
		return
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		s.t.Errorf("webhook = %d", resp.StatusCode)
	}
}

func (s *payStack) transfersFor(id uuid.UUID) []payments.Transfer {
	var out []payments.Transfer
	for _, t := range s.bank.All() {
		if strings.HasPrefix(t.Reference, "invoice:"+id.String()+":") {
			out = append(out, t)
		}
	}
	return out
}

func (s *payStack) paidEvents(id uuid.UUID) int {
	s.t.Helper()
	var n int
	if err := s.pool.QueryRow(s.ctx, `SELECT count(*) FROM outbox_events
		WHERE subject = $1 AND convert_from(envelope,'UTF8')::jsonb->'data'->>'invoice_id' = $2`,
		events.SubjectInvoicePaid, id.String()).Scan(&n); err != nil {
		s.t.Fatal(err)
	}
	return n
}

func TestIntegrationInvoicePayOnce(t *testing.T) {
	s := newPayStack(t, true)
	inv := s.invoice(ownerID, 0.1+0.2)

	var mu sync.Mutex
	codes := map[int]int{}
	var wg sync.WaitGroup
	for range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			code, _ := s.pay(inv.ID, customer, `{"expected_amount_cents":30}`)
			mu.Lock()
			codes[code]++
			mu.Unlock()
		}()
	}
	wg.Wait()
	if codes[202] != 1 || codes[200] != 19 {
		t.Fatalf("codes = %v", codes)
	}
	all := s.transfersFor(inv.ID)
	if len(all) != 1 || all[0].Amount != 30 || all[0].From != "acct-customer-"+ownerID || all[0].To != "acct-company-company" {
		t.Fatalf("transfers = %+v", all)
	}
	if _, err := s.svc.SetAmount(s.ctx, inv.ID, 5); !errors.Is(err, ErrInvalidStatus) {
		t.Fatalf("amount edited while processing: %v", err)
	}

	settled := s.bank.Set(all[0].ID, payments.TransferSettled, "")
	for i := range 9 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s.webhook([]string{"a", "b", "c"}[i%3]+inv.ID.String(), settled)
		}()
	}
	wg.Wait()
	got := s.get(inv.ID, customer)
	if got.Status != "paid" || got.Payable || got.Payment == nil || got.Payment.State != "settled" || !got.Payment.Simulated {
		t.Fatalf("after settle: %+v %+v", got, got.Payment)
	}
	if n := s.paidEvents(inv.ID); n != 1 {
		t.Fatalf("invoices.paid published %d times", n)
	}
	if code, _ := s.pay(inv.ID, customer, ""); code != 409 {
		t.Fatalf("paying a paid invoice = %d", code)
	}
	if _, body := s.do(http.MethodGet, "/invoices/"+inv.ID.String(), customer, ""); strings.Contains(body, "trf_") || strings.Contains(body, "acct") {
		t.Fatalf("customer sees bank identifiers: %s", body)
	}
}

func TestIntegrationInvoiceWhoMayPayWhat(t *testing.T) {
	s := newPayStack(t, true)
	foreign := s.invoice(uuid.NewString(), 10)
	draft, err := s.svc.CreateFromJob(s.ctx, uuid.NewString(), ownerID)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name  string
		id    uuid.UUID
		token string
		want  int
	}{
		{"another customer's", foreign.ID, customer, 404},
		{"unknown", uuid.New(), customer, 404},
		{"unknown as staff", uuid.New(), admin, 404},
		{"own draft is not visible", draft.ID, customer, 404},
		{"draft of 0", draft.ID, admin, 409},
		{"staff may pay", foreign.ID, admin, 202},
	} {
		if code, body := s.pay(c.id, c.token, ""); code != c.want {
			t.Errorf("%s = %d %s, want %d", c.name, code, body, c.want)
		}
	}
}

func TestIntegrationInvoiceFailureReturnAndAmounts(t *testing.T) {
	s := newPayStack(t, true)
	inv := s.invoice(ownerID, 12.34)
	if code, body := s.pay(inv.ID, customer, `{"expected_amount_cents":1233}`); code != 409 || body != `{"error":"amount_changed"}` {
		t.Fatalf("stale amount: %d %s", code, body)
	}
	if len(s.transfersFor(inv.ID)) != 0 || s.get(inv.ID, customer).Status != "pending" {
		t.Fatal("a refused request started something")
	}

	s.bank.State, s.bank.FailureCode = payments.TransferFailed, payments.FailInsufficient
	if code, _ := s.pay(inv.ID, customer, ""); code != 202 {
		t.Fatalf("pay = %d", code)
	}
	got := s.get(inv.ID, customer)
	if got.Status != "pending" || !got.Payable || got.Payment.FailureCode != "insufficient_funds" {
		t.Fatalf("failed: %+v %+v", got, got.Payment)
	}
	s.bank.State, s.bank.FailureCode = "", ""
	s.pay(inv.ID, customer, `{"expected_amount_cents":1234}`)
	again := s.get(inv.ID, customer)
	if again.Status != "processing" || !again.Payment.UpdatedAt.After(got.Payment.UpdatedAt) {
		t.Fatalf("retry: %+v %+v", again, again.Payment)
	}
	keys := s.bank.Keys()
	if len(keys) != 2 || keys[0] == keys[1] {
		t.Fatalf("keys = %v", keys)
	}
	_, list := s.do(http.MethodGet, "/invoices?limit=500", customer, "")
	var page struct {
		Items []Invoice `json:"items"`
	}
	if err := json.Unmarshal([]byte(list), &page); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, i := range page.Items {
		if i.ID == inv.ID {
			found = i.Payment != nil && i.Payment.State == "processing" && strings.Contains(list, `"payable":false`)
		}
	}
	if !found {
		t.Fatalf("list lacks payable/payment: %s", list)
	}

	var tr payments.Transfer
	for _, x := range s.transfersFor(inv.ID) {
		if x.State == payments.TransferPending {
			tr = x
		}
	}
	s.webhook("s-"+tr.ID, s.bank.Set(tr.ID, payments.TransferSettled, ""))
	s.webhook("r-"+tr.ID, s.bank.Set(tr.ID, payments.TransferReturned, ""))
	for status, want := range map[string]bool{"payment_returned": true, "paid": false, "pending": false} {
		_, body := s.do(http.MethodGet, "/invoices?limit=500&status="+status, customer, "")
		if strings.Contains(body, inv.ID.String()) != want {
			t.Errorf("status=%s lists it: %v", status, !want)
		}
		if _, csv := s.do(http.MethodGet, "/invoices/export/csv?status="+status, admin, ""); strings.Contains(csv, inv.ID.String()) != want {
			t.Errorf("export status=%s has it: %v", status, !want)
		}
	}
	_, attempts := s.do(http.MethodGet, "/invoices/"+inv.ID.String()+"/payments", admin, "")
	var list2 struct {
		Payments []payments.Attempt `json:"payments"`
	}
	if err := json.Unmarshal([]byte(attempts), &list2); err != nil || len(list2.Payments) != 2 || list2.Payments[0].State != "returned" {
		t.Fatalf("attempts = %s", attempts)
	}
	got = s.get(inv.ID, customer)
	if got.Status != "payment_returned" || !got.Payable || got.Payment.FailureCode != "returned" {
		t.Fatalf("returned: %+v %+v", got, got.Payment)
	}
	if _, err := s.svc.SetAmount(s.ctx, inv.ID, 1); !errors.Is(err, ErrInvalidStatus) {
		t.Fatalf("returned invoice edited: %v", err)
	}
	if code, body := s.do(http.MethodPost, "/invoices/"+inv.ID.String()+"/reopen", admin, ""); code != 200 || !strings.Contains(body, `"status":"pending"`) {
		t.Fatalf("reopen: %d %s", code, body)
	}
	if _, err := s.svc.SetAmount(s.ctx, inv.ID, 15); err != nil {
		t.Fatal(err)
	}
}

// An edit racing a payment: one wins, and the money matches what the customer
// confirmed or nothing moves.
func TestIntegrationInvoiceEditRacesPayment(t *testing.T) {
	s := newPayStack(t, true)
	for i := range 20 {
		inv := s.invoice(ownerID, 100)
		var wg sync.WaitGroup
		var code int
		var editErr error
		wg.Add(2)
		go func() {
			defer wg.Done()
			code, _ = s.pay(inv.ID, customer, `{"expected_amount_cents":10000}`)
		}()
		go func() {
			defer wg.Done()
			_, editErr = s.svc.SetAmount(s.ctx, inv.ID, 200)
		}()
		wg.Wait()
		all := s.transfersFor(inv.ID)
		switch {
		case code == 202 && errors.Is(editErr, ErrInvalidStatus) && len(all) == 1 && all[0].Amount == 10000:
		case code == 409 && editErr == nil && len(all) == 0:
		default:
			t.Fatalf("round %d: %d %v %+v", i, code, editErr, all)
		}
	}
}

func TestIntegrationInvoiceWithoutProvider(t *testing.T) {
	s := newPayStack(t, false)
	inv := s.invoice(ownerID, 10)
	for _, token := range []string{customer, admin} {
		if code, body := s.pay(inv.ID, token, `{"expected_amount_cents":1000}`); code != 503 || body != `{"error":"payments unavailable"}` {
			t.Fatalf("pay = %d %s", code, body)
		}
	}
	if got := s.get(inv.ID, customer); got.Status != "pending" || got.Payable || got.Payment != nil {
		t.Fatalf("invoice = %+v", got)
	}
	if code, _ := s.do(http.MethodPost, "/internal/bank/webhook", admin, `{}`); code != 404 {
		t.Fatalf("webhook = %d", code)
	}
}
