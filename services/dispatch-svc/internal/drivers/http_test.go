package drivers

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/tobiasworkstech/truck_work/pkg/auth"
)

// newTestServer wires the real Handler behind the real dev-login auth
// middleware. The Service is nil on purpose: every case below is an
// RBAC rejection that must short-circuit *before* any Service call —
// the driver roster is back-office PII and staff-only. If a guard
// regresses, the nil Service panics and the test fails loudly.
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

func TestAuth_MissingTokenIs401(t *testing.T) {
	srv := newTestServer()
	defer srv.Close()
	if code := do(t, srv, http.MethodGet, "/drivers", "", ""); code != http.StatusUnauthorized {
		t.Fatalf("no token GET /drivers = %d, want 401", code)
	}
}

func TestRBAC_RosterIsStaffOnly(t *testing.T) {
	srv := newTestServer()
	defer srv.Close()
	// notably: a driver must not be able to enumerate other drivers.
	cases := []struct {
		method, path string
	}{
		{http.MethodGet, "/drivers"},
		{http.MethodGet, "/drivers?limit=10"},
		{http.MethodGet, "/drivers/22222222-2222-2222-2222-222222222222"},
		{http.MethodPost, "/drivers"},
		{http.MethodPost, "/drivers/onboard"},
	}
	for _, token := range []string{"truckwork-dev-driver", "truckwork-dev-customer"} {
		for _, c := range cases {
			if code := do(t, srv, c.method, c.path, token, `{}`); code != http.StatusForbidden {
				t.Errorf("%s %s %s = %d, want 403", token, c.method, c.path, code)
			}
		}
	}
}

func TestValidation_StaffBadInputIs400(t *testing.T) {
	srv := newTestServer()
	defer srv.Close()
	cases := []struct {
		name, method, path, body string
	}{
		{"create malformed json", http.MethodPost, "/drivers", `{not json`},
		{"create missing name", http.MethodPost, "/drivers", `{}`},
		{"onboard missing email", http.MethodPost, "/drivers/onboard", `{"name":"Bob"}`},
		{"get bad id", http.MethodGet, "/drivers/not-a-uuid", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if code := do(t, srv, c.method, c.path, "truckwork-dev-admin", c.body); code != http.StatusBadRequest {
				t.Fatalf("admin %s %s = %d, want 400", c.method, c.path, code)
			}
		})
	}
}

func TestDutyRBACAndValidation(t *testing.T) {
	srv := newTestServer()
	defer srv.Close()
	id := "/drivers/22222222-2222-2222-2222-222222222222/duty"
	cases := []struct {
		name, method, path, token, body string
		want                            int
	}{
		{"no token me", "GET", "/drivers/me", "", "", 401},
		{"staff is not a driver", "GET", "/drivers/me", "truckwork-dev-admin", "", 403},
		{"customer me", "GET", "/drivers/me", "truckwork-dev-customer", "", 403},
		{"customer my duty", "PUT", "/drivers/me/duty", "truckwork-dev-customer", `{"on_duty":true}`, 403},
		{"driver cannot set another's duty", "PUT", id, "truckwork-dev-driver", `{"on_duty":false}`, 403},
		{"missing on_duty", "PUT", "/drivers/me/duty", "truckwork-dev-driver", `{}`, 400},
		{"staff missing on_duty", "PUT", id, "truckwork-dev-admin", `{}`, 400},
		{"staff bad id", "PUT", "/drivers/nope/duty", "truckwork-dev-admin", `{"on_duty":true}`, 400},
	}
	for _, c := range cases {
		if got := do(t, srv, c.method, c.path, c.token, c.body); got != c.want {
			t.Errorf("%s = %d, want %d", c.name, got, c.want)
		}
	}
}
