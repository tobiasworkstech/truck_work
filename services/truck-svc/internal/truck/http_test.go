package truck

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
// RBAC or input-validation rejection that must short-circuit *before*
// any Service call, so these tests prove the security/validation layer
// without needing Postgres. If a guard regresses and lets a request
// through, the nil Service panics and the test fails loudly.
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

const truckID = "/trucks/11111111-1111-1111-1111-111111111111"

func TestAuth_MissingTokenIs401(t *testing.T) {
	srv := newTestServer()
	defer srv.Close()
	if code := do(t, srv, http.MethodGet, "/trucks", "", ""); code != http.StatusUnauthorized {
		t.Fatalf("no token GET /trucks = %d, want 401", code)
	}
}

func TestRBAC_NonStaffHaveNoTruckAccess(t *testing.T) {
	srv := newTestServer()
	defer srv.Close()
	// trucks are back-office inventory: drivers and customers are in no
	// allow-list — every route must 403 for both.
	cases := []struct {
		method, path string
	}{
		{http.MethodGet, "/trucks"},
		{http.MethodPost, "/trucks"},
		{http.MethodGet, truckID},
		{http.MethodPost, truckID + "/status"},
	}
	for _, token := range []string{"truckwork-dev-driver", "truckwork-dev-customer"} {
		for _, c := range cases {
			if code := do(t, srv, c.method, c.path, token, `{}`); code != http.StatusForbidden {
				t.Errorf("%s %s %s = %d, want 403", token, c.method, c.path, code)
			}
		}
	}
}

func TestValidation_CreateRejectsBadInput(t *testing.T) {
	srv := newTestServer()
	defer srv.Close()
	cases := map[string]string{
		"malformed json": `{not json`,
		"missing name":   `{"type":"flatbed","status":"available"}`,
		"missing type":   `{"name":"T-1","status":"available"}`,
		"missing status": `{"name":"T-1","type":"flatbed"}`,
		"unknown status": `{"name":"T-1","type":"flatbed","status":"parked"}`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			if code := do(t, srv, http.MethodPost, "/trucks", "truckwork-dev-admin", body); code != http.StatusBadRequest {
				t.Fatalf("admin POST /trucks (%s) = %d, want 400", name, code)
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
		{http.MethodGet, "/trucks/not-a-uuid"},
		{http.MethodPost, "/trucks/not-a-uuid/status"},
	}
	for _, c := range cases {
		if code := do(t, srv, c.method, c.path, "truckwork-dev-admin", `{"status":"available"}`); code != http.StatusBadRequest {
			t.Errorf("admin %s %s = %d, want 400", c.method, c.path, code)
		}
	}
}

func TestValidation_UpdateStatusRequiresStatus(t *testing.T) {
	srv := newTestServer()
	defer srv.Close()
	cases := map[string]string{
		"malformed json": `{not json`,
		"empty status":   `{"status":""}`,
		"no body":        ``,
		"unknown status": `{"status":"scrapped"}`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			if code := do(t, srv, http.MethodPost, truckID+"/status", "truckwork-dev-admin", body); code != http.StatusBadRequest {
				t.Fatalf("status update (%s) = %d, want 400", name, code)
			}
		})
	}
}
