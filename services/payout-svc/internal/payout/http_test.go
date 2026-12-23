package payout

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/tobiasworkstech/truck_work/pkg/auth"
	"github.com/tobiasworkstech/truck_work/pkg/payments"
)

// newTestServer wires the real Handler behind the real dev-login auth
// middleware. The Service is nil on purpose: every case below is an
// RBAC or input-validation rejection that must short-circuit *before*
// any Service call, so these tests prove the security/validation layer
// without needing Postgres or NATS. If a guard regresses and lets a
// request through, the nil Service panics and the test fails loudly.
//
// The driver-scoping rewrite in list/get DOES reach the Service, so it
// is covered by the full-stack tests in integration_test.go instead.
func newTestServer() *httptest.Server {
	h := NewHandler(nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	mux := http.NewServeMux()
	h.Register(mux, auth.NewDevVerifier().Middleware)
	return httptest.NewServer(mux)
}

func do(t *testing.T, srv *httptest.Server, method, path, token, body string) int {
	t.Helper()
	req, err := http.NewRequest(method, srv.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("do request: %v", err)
	}
	defer resp.Body.Close()
	return resp.StatusCode
}

const payoutID = "/payouts/11111111-1111-1111-1111-111111111111"

func TestAuth_MissingTokenIs401(t *testing.T) {
	srv := newTestServer()
	defer srv.Close()
	if code := do(t, srv, http.MethodGet, "/payouts", "", ""); code != http.StatusUnauthorized {
		t.Fatalf("no token GET /payouts = %d, want 401", code)
	}
}

func TestRBAC_CustomerHasNoPayoutAccess(t *testing.T) {
	srv := newTestServer()
	defer srv.Close()
	// customer is in no payout allow-list at all — every route must 403.
	cases := []struct {
		method, path string
	}{
		{http.MethodGet, "/payouts"},
		{http.MethodPost, "/payouts"},
		{http.MethodGet, payoutID},
		{http.MethodPut, payoutID},
		{http.MethodPost, payoutID + "/pay"},
		{http.MethodGet, payoutID + "/payments"},
		{http.MethodPost, payoutID + "/reopen"},
	}
	for _, c := range cases {
		if code := do(t, srv, c.method, c.path, "truckwork-dev-customer", `{}`); code != http.StatusForbidden {
			t.Errorf("customer %s %s = %d, want 403", c.method, c.path, code)
		}
	}
}

func TestRBAC_DriverCannotMutatePayouts(t *testing.T) {
	srv := newTestServer()
	defer srv.Close()
	// drivers may read (scoped to themselves) but never create, edit, or pay.
	cases := []struct {
		method, path string
	}{
		{http.MethodPost, "/payouts"},
		{http.MethodPut, payoutID},
		{http.MethodPost, payoutID + "/pay"},
		{http.MethodGet, payoutID + "/payments"},
		{http.MethodPost, payoutID + "/reopen"},
	}
	for _, c := range cases {
		if code := do(t, srv, c.method, c.path, "truckwork-dev-driver", `{}`); code != http.StatusForbidden {
			t.Errorf("driver %s %s = %d, want 403", c.method, c.path, code)
		}
	}
}

func TestValidation_CreateRejectsBadInput(t *testing.T) {
	srv := newTestServer()
	defer srv.Close()
	cases := map[string]string{
		"malformed json":    `{not json`,
		"negative amount":   `{"driver_id":"22222222-2222-2222-2222-222222222222","amount":-10}`,
		"missing driver_id": `{"amount":50}`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			if code := do(t, srv, http.MethodPost, "/payouts", "truckwork-dev-admin", body); code != http.StatusBadRequest {
				t.Fatalf("admin POST /payouts (%s) = %d, want 400", name, code)
			}
		})
	}
}

func TestValidation_BadIDIs400(t *testing.T) {
	srv := newTestServer()
	defer srv.Close()
	cases := []struct {
		method, path string
	}{
		{http.MethodGet, "/payouts/not-a-uuid"},
		{http.MethodPut, "/payouts/not-a-uuid"},
		{http.MethodPost, "/payouts/not-a-uuid/pay"},
		{http.MethodGet, "/payouts/not-a-uuid/payments"},
		{http.MethodPost, "/payouts/not-a-uuid/reopen"},
	}
	for _, c := range cases {
		if code := do(t, srv, c.method, c.path, "truckwork-dev-admin", `{}`); code != http.StatusBadRequest {
			t.Errorf("admin %s %s = %d, want 400", c.method, c.path, code)
		}
	}
}

func TestValidation_SetAmountRejectsBadBody(t *testing.T) {
	srv := newTestServer()
	defer srv.Close()
	if code := do(t, srv, http.MethodPut, payoutID, "truckwork-dev-admin", `{not json`); code != http.StatusBadRequest {
		t.Fatalf("PUT with malformed body = %d, want 400", code)
	}
}

func TestValidation_ListRejectsBadCursor(t *testing.T) {
	srv := newTestServer()
	defer srv.Close()
	if code := do(t, srv, http.MethodGet, "/payouts?cursor=%21%21%21", "truckwork-dev-admin", ""); code != http.StatusBadRequest {
		t.Fatalf("GET /payouts with garbage cursor = %d, want 400", code)
	}
}

func TestValidation_ListRejectsBadDriverID(t *testing.T) {
	srv := newTestServer()
	defer srv.Close()
	if code := do(t, srv, http.MethodGet, "/payouts?driver_id=nope", "truckwork-dev-admin", ""); code != http.StatusBadRequest {
		t.Fatalf("GET /payouts?driver_id=nope = %d, want 400", code)
	}
}

// A driver's view says only "processing" or "paid" about a payment.
func TestHideFromDriver(t *testing.T) {
	now := time.Now()
	info := func(state string) *payments.Info {
		return &payments.Info{State: state, FailureCode: "insufficient_funds"}
	}
	for _, c := range []struct {
		status, state       string
		wantStatus          string
		wantPayment, paidAt bool
	}{
		{"pending", "failed", "pending", false, false},
		{"payment_returned", "returned", "pending", false, false},
		{"processing", "processing", "processing", true, false},
		{"paid", "settled", "paid", true, true},
	} {
		p := Payout{Status: c.status, Payable: true, Payment: info(c.state)}
		if c.paidAt {
			p.PaidAt = &now
		}
		p.hideFromDriver()
		if p.Status != c.wantStatus || p.Payable || (p.Payment != nil) != c.wantPayment ||
			(p.Payment != nil && p.Payment.FailureCode != "") {
			t.Errorf("%s/%s: %+v %+v", c.status, c.state, p, p.Payment)
		}
	}
}

// Unsigned calls to the webhook are refused without a token or a database.
func TestWebhookNeedsASignature(t *testing.T) {
	engine := payments.NewEngine(payments.Options{Kind: "payout", WebhookSecret: "s"}, nil,
		payments.NewSimClient("http://bank.invalid", "k"), nil, nil, nil, nil)
	mux := http.NewServeMux()
	NewHandler(nil, slog.New(slog.NewTextHandler(io.Discard, nil))).UsePayments(engine).
		Register(mux, auth.NewDevVerifier().Middleware)
	srv := httptest.NewServer(mux)
	defer srv.Close()
	for _, token := range []string{"", "truckwork-dev-admin"} {
		if code := do(t, srv, http.MethodPost, "/internal/bank/webhook", token, `{}`); code != http.StatusUnauthorized {
			t.Errorf("unsigned webhook (token %q) = %d, want 401", token, code)
		}
	}
	// Without a provider there is no webhook at all.
	off := newTestServer()
	defer off.Close()
	if code := do(t, off, http.MethodPost, "/internal/bank/webhook", "", `{}`); code != http.StatusNotFound {
		t.Errorf("webhook with no provider = %d, want 404", code)
	}
}
