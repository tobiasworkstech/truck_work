package tracking

import (
	"encoding/json"
	"fmt"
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
// any Service call, so these tests prove the security layer without
// PostGIS or NATS. If a guard regresses and lets a request through,
// the nil Service panics and the test fails loudly.
//
// The history ownership checks DO reach the Service (job-access
// lookup), so they live in integration_test.go.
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
	cases := []struct {
		method, path string
	}{
		{http.MethodPost, "/tracking/ping"},
		{http.MethodGet, "/tracking/live"},
		{http.MethodGet, "/tracking/history/11111111-1111-1111-1111-111111111111"},
		{http.MethodGet, "/tracking/geofences"},
		{http.MethodPost, "/tracking/geofences"},
		{http.MethodDelete, "/tracking/geofences/11111111-1111-1111-1111-111111111111"},
	}
	for _, c := range cases {
		if code := do(t, srv, c.method, c.path, "", `{}`); code != http.StatusUnauthorized {
			t.Errorf("no token %s %s = %d, want 401", c.method, c.path, code)
		}
	}
}

func TestRBAC_CustomerCannotPing(t *testing.T) {
	srv := newTestServer()
	defer srv.Close()
	// only drivers (and staff) produce GPS samples — a customer token
	// writing location rows would pollute the live map and could fire
	// geofence automation.
	if code := do(t, srv, http.MethodPost, "/tracking/ping", "truckwork-dev-customer", `{"job_id":"x"}`); code != http.StatusForbidden {
		t.Fatalf("customer POST /tracking/ping = %d, want 403", code)
	}
}

func TestRBAC_LiveMapIsStaffOnly(t *testing.T) {
	srv := newTestServer()
	defer srv.Close()
	// /tracking/live exposes every driver's position — admin LiveMap only.
	for _, token := range []string{"truckwork-dev-driver", "truckwork-dev-customer"} {
		if code := do(t, srv, http.MethodGet, "/tracking/live", token, ""); code != http.StatusForbidden {
			t.Errorf("%s GET /tracking/live = %d, want 403", token, code)
		}
	}
}

func TestRBAC_GeofencesAreStaffOnly(t *testing.T) {
	srv := newTestServer()
	defer srv.Close()
	// geofences drive downstream automation (enter/exit events) — only
	// staff may author, list, or delete them.
	cases := []struct {
		method, path string
	}{
		{http.MethodPost, "/tracking/geofences"},
		{http.MethodGet, "/tracking/geofences"},
		{http.MethodDelete, "/tracking/geofences/11111111-1111-1111-1111-111111111111"},
	}
	for _, token := range []string{"truckwork-dev-driver", "truckwork-dev-customer"} {
		for _, c := range cases {
			if code := do(t, srv, c.method, c.path, token, `{}`); code != http.StatusForbidden {
				t.Errorf("%s %s %s = %d, want 403", token, c.method, c.path, code)
			}
		}
	}
}

func TestValidation_AdminInputsAre400(t *testing.T) {
	srv := newTestServer()
	defer srv.Close()
	cases := []struct {
		name, method, path, body string
	}{
		{"ping malformed json", http.MethodPost, "/tracking/ping", `{not json`},
		{"ping missing job_id", http.MethodPost, "/tracking/ping", `{"latitude":1,"longitude":2}`},
		{"delete zone bad id", http.MethodDelete, "/tracking/geofences/not-a-uuid", ""},
		{"create zone malformed json", http.MethodPost, "/tracking/geofences", `{not json`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if code := do(t, srv, c.method, c.path, "truckwork-dev-admin", c.body); code != http.StatusBadRequest {
				t.Fatalf("admin %s %s = %d, want 400", c.method, c.path, code)
			}
		})
	}
}

// A driver asking for history of a malformed job id must be rejected
// before the access lookup (nil Service would panic otherwise).
func TestValidation_DriverHistoryBadJobIDIs400(t *testing.T) {
	srv := newTestServer()
	defer srv.Close()
	if code := do(t, srv, http.MethodGet, "/tracking/history/not-a-uuid", "truckwork-dev-driver", ""); code != http.StatusBadRequest {
		t.Fatalf("driver GET history with bad id = %d, want 400", code)
	}
}

// Same for a driver ping: the job-ownership check parses the job id
// before the access lookup, so a malformed id is a 400 (nil Service
// would panic if the guard regressed).
func TestValidation_DriverPingBadJobIDIs400(t *testing.T) {
	srv := newTestServer()
	defer srv.Close()
	if code := do(t, srv, http.MethodPost, "/tracking/ping", "truckwork-dev-driver", `{"job_id":"not-a-uuid","latitude":1,"longitude":2}`); code != http.StatusBadRequest {
		t.Fatalf("driver ping with bad job id = %d, want 400", code)
	}
}

// A ping without a position used to be stored as 0,0.
func TestPingNeedsAPosition(t *testing.T) {
	srv := newTestServer()
	defer srv.Close()
	for _, body := range []string{
		`{"job_id":"j"}`,
		`{"job_id":"j","latitude":1}`,
		`{"job_id":"j","longitude":1}`,
		`{"job_id":"j","latitude":null,"longitude":1}`,
		`{"job_id":"j","latitude":90.1,"longitude":1}`,
		`{"job_id":"j","latitude":-91,"longitude":1}`,
		`{"job_id":"j","latitude":1,"longitude":180.5}`,
		`{"job_id":"j","latitude":1,"longitude":-181}`,
	} {
		if code := do(t, srv, http.MethodPost, "/tracking/ping", "truckwork-dev-admin", body); code != http.StatusBadRequest {
			t.Errorf("ping %s = %d, want 400", body, code)
		}
	}
}

func TestPingPositionKeepsSentZeroAndLimits(t *testing.T) {
	for _, want := range [][2]float64{{0, 0}, {0, 12.5}, {90, 180}, {-90, -180}} {
		var req PingRequest
		body := fmt.Sprintf(`{"latitude":%v,"longitude":%v}`, want[0], want[1])
		if err := json.Unmarshal([]byte(body), &req); err != nil {
			t.Fatal(err)
		}
		if lat, lng, ok := req.position(); !ok || lat != want[0] || lng != want[1] {
			t.Errorf("position %s = %v, %v, %v", body, lat, lng, ok)
		}
	}
}
