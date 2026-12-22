package jobs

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
// without needing Postgres or NATS. If a guard regresses and lets a
// request through, the nil Service panics and the test fails loudly.
func newTestServer() *httptest.Server {
	h := NewHandler(nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	mux := http.NewServeMux()
	h.Register(mux, auth.NewDevVerifier().Middleware)
	return httptest.NewServer(mux)
}

func do(t *testing.T, srv *httptest.Server, method, path, token, body string) int {
	t.Helper()
	var r *strings.Reader
	if body != "" {
		r = strings.NewReader(body)
	} else {
		r = strings.NewReader("")
	}
	req, err := http.NewRequest(method, srv.URL+path, r)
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

func TestRBAC_CustomerCannotCreateJob(t *testing.T) {
	srv := newTestServer()
	defer srv.Close()
	// customer is not in the create allow-list {dispatcher, admin} → 403,
	// rejected by roleGuard before the (nil) Service is touched.
	if code := do(t, srv, http.MethodPost, "/jobs", "truckwork-dev-customer", `{}`); code != http.StatusForbidden {
		t.Fatalf("customer POST /jobs = %d, want 403", code)
	}
}

func TestRBAC_DriverCannotAssign(t *testing.T) {
	srv := newTestServer()
	defer srv.Close()
	id := "/jobs/11111111-1111-1111-1111-111111111111/assign"
	if code := do(t, srv, http.MethodPost, id, "truckwork-dev-driver", `{}`); code != http.StatusForbidden {
		t.Fatalf("driver POST assign = %d, want 403", code)
	}
}

func TestRBAC_DriverCannotSetArbitraryStatus(t *testing.T) {
	srv := newTestServer()
	defer srv.Close()
	// drivers may only set en_route/on_site/en_route_dropoff/completed;
	// "assigned" must be refused with 403 before reaching the Service.
	id := "/jobs/11111111-1111-1111-1111-111111111111/status"
	if code := do(t, srv, http.MethodPost, id, "truckwork-dev-driver", `{"status":"assigned"}`); code != http.StatusForbidden {
		t.Fatalf("driver setting status=assigned = %d, want 403", code)
	}
}

func TestAuth_MissingTokenIs401(t *testing.T) {
	srv := newTestServer()
	defer srv.Close()
	if code := do(t, srv, http.MethodGet, "/jobs", "", ""); code != http.StatusUnauthorized {
		t.Fatalf("no token GET /jobs = %d, want 401", code)
	}
}

func TestValidation_CreateRejectsBadInput(t *testing.T) {
	srv := newTestServer()
	defer srv.Close()
	cases := map[string]string{
		"malformed json":  `{not json`,
		"missing fields":  `{"pickup":"A"}`,
		"bad coordinates": `{"customer_id":"11111111-1111-1111-1111-111111111111","pickup":"A","dropoff":"B","scheduled_at":"2026-05-28T00:00:00Z","pickup_lat":999,"pickup_lng":0}`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			if code := do(t, srv, http.MethodPost, "/jobs", "truckwork-dev-admin", body); code != http.StatusBadRequest {
				t.Fatalf("admin POST /jobs (%s) = %d, want 400", name, code)
			}
		})
	}
}

func TestValidation_GetRejectsBadID(t *testing.T) {
	srv := newTestServer()
	defer srv.Close()
	if code := do(t, srv, http.MethodGet, "/jobs/not-a-uuid", "truckwork-dev-admin", ""); code != http.StatusBadRequest {
		t.Fatalf("GET /jobs/not-a-uuid = %d, want 400", code)
	}
}

func TestValidation_ListRejectsBadCursor(t *testing.T) {
	srv := newTestServer()
	defer srv.Close()
	if code := do(t, srv, http.MethodGet, "/jobs?cursor=%21%21%21", "truckwork-dev-admin", ""); code != http.StatusBadRequest {
		t.Fatalf("GET /jobs with garbage cursor = %d, want 400", code)
	}
}

func TestValidation_AssignRequiresDriverID(t *testing.T) {
	srv := newTestServer()
	defer srv.Close()
	id := "/jobs/11111111-1111-1111-1111-111111111111/assign"
	if code := do(t, srv, http.MethodPost, id, "truckwork-dev-admin", `{}`); code != http.StatusBadRequest {
		t.Fatalf("assign without driver_id = %d, want 400", code)
	}
}
