package invoice

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/tobiasworkstech/truck_work/pkg/auth"
	"github.com/tobiasworkstech/truck_work/pkg/payments"
)

// The service is nil: every case must be refused before it is reached.
func TestPaymentRoutesRBAC(t *testing.T) {
	engine := payments.NewEngine(payments.Options{Kind: "invoice", WebhookSecret: "s"}, nil,
		payments.NewSimClient("http://bank.invalid", "k"), nil, nil, nil, nil)
	mux := http.NewServeMux()
	NewHandler(nil, nil, nil, slog.New(slog.NewTextHandler(io.Discard, nil))).UsePayments(engine).
		Register(mux, auth.NewDevVerifier().Middleware)
	srv := httptest.NewServer(mux)
	defer srv.Close()

	const id = "/invoices/11111111-1111-1111-1111-111111111111"
	for _, c := range []struct {
		method, path, token string
		key                 string
		want                int
	}{
		{"POST", id + "/pay", "", "", 401},
		{"GET", id + "/payments", "", "", 401},
		{"POST", id + "/reopen", "", "", 401},
		{"POST", id + "/pay", "truckwork-dev-driver", "", 403},
		{"GET", id + "/payments", "truckwork-dev-driver", "", 403},
		{"GET", id + "/payments", "truckwork-dev-customer", "", 403},
		{"POST", id + "/reopen", "truckwork-dev-driver", "", 403},
		{"POST", id + "/reopen", "truckwork-dev-customer", "", 403},
		{"POST", "/invoices/nope/pay", "truckwork-dev-customer", "", 400},
		{"GET", "/invoices/nope/payments", "truckwork-dev-admin", "", 400},
		{"POST", "/invoices/nope/reopen", "truckwork-dev-admin", "", 400},
		{"POST", id + "/pay", "truckwork-dev-customer", strings.Repeat("k", 201), 400},
		{"POST", id + "/pay", "truckwork-dev-customer", "with space", 400},
		{"POST", "/internal/bank/webhook", "truckwork-dev-admin", "", 401},
	} {
		req, err := http.NewRequest(c.method, srv.URL+c.path, nil)
		if err != nil {
			t.Fatal(err)
		}
		if c.token != "" {
			req.Header.Set("Authorization", "Bearer "+c.token)
		}
		if c.key != "" {
			req.Header.Set("Idempotency-Key", c.key)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != c.want {
			t.Errorf("%s %s %s = %d, want %d", c.token, c.method, c.path, resp.StatusCode, c.want)
		}
	}
}

func TestPayableStatus(t *testing.T) {
	c := "c"
	for _, tc := range []struct {
		status   string
		amount   float64
		customer *string
		want     bool
	}{
		{"pending", 10, &c, true},
		{"payment_returned", 10, &c, true},
		{"draft", 10, &c, false},
		{"processing", 10, &c, false},
		{"paid", 10, &c, false},
		{"cancelled", 10, &c, false},
		{"on_hold", 10, &c, false},
		{"pending", 0, &c, false},
		{"pending", 10, nil, false},
	} {
		if got := payableStatus(tc.status, tc.amount, tc.customer); got != tc.want {
			t.Errorf("%s %v = %v", tc.status, tc.amount, got)
		}
	}
}
