package invoice

import (
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/tobiasworkstech/truck_work/pkg/auth"
)

func TestValidateAmount(t *testing.T) {
	for _, a := range []float64{0.01, 1, 19.99, 100.5, 9999999999.99} {
		if err := ValidateAmount(a); err != nil {
			t.Errorf("ValidateAmount(%v) = %v, want ok", a, err)
		}
	}
	for _, a := range []float64{0, -1, 0.001, 10.005, 1e10, math.NaN(), math.Inf(1)} {
		if ValidateAmount(a) == nil {
			t.Errorf("ValidateAmount(%v) accepted", a)
		}
	}
}

func TestCanSetAmount(t *testing.T) {
	for status, want := range map[string]bool{
		"draft": true, "pending": true, "paid": false, "overdue": false, "cancelled": false, "": false,
	} {
		if got := canSetAmount(status); got != want {
			t.Errorf("canSetAmount(%q) = %v, want %v", status, got, want)
		}
	}
}

// The Service is nil, so every case must be answered before it is used.
func TestSetAmountGuards(t *testing.T) {
	mux := http.NewServeMux()
	NewHandler(nil, nil, nil, slog.New(slog.NewTextHandler(io.Discard, nil))).
		Register(mux, auth.NewDevVerifier().Middleware)
	const id = "/invoices/99999999-9999-9999-9999-999999999999"
	for _, tc := range []struct {
		name, token, path, body string
		want                    int
	}{
		{"no token", "", id, `{"amount":5}`, http.StatusUnauthorized},
		{"customer", "truckwork-dev-customer", id, `{"amount":5}`, http.StatusForbidden},
		{"driver", "truckwork-dev-driver", id, `{"amount":5}`, http.StatusForbidden},
		{"bad id", "truckwork-dev-admin", "/invoices/nope", `{"amount":5}`, http.StatusBadRequest},
		{"bad body", "truckwork-dev-admin", id, `{`, http.StatusBadRequest},
		{"missing amount", "truckwork-dev-admin", id, `{}`, http.StatusBadRequest},
		{"zero", "truckwork-dev-admin", id, `{"amount":0}`, http.StatusBadRequest},
		{"negative", "truckwork-dev-admin", id, `{"amount":-5}`, http.StatusBadRequest},
		{"fraction of a cent", "truckwork-dev-admin", id, `{"amount":1.005}`, http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPut, tc.path, strings.NewReader(tc.body))
			if tc.token != "" {
				req.Header.Set("Authorization", "Bearer "+tc.token)
			}
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)
			if rec.Code != tc.want {
				t.Errorf("status = %d, want %d (%s)", rec.Code, tc.want, rec.Body)
			}
		})
	}
}
