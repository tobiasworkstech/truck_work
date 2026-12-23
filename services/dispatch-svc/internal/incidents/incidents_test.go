package incidents

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/tobiasworkstech/truck_work/pkg/auth"
)

const (
	bob = "22222222-2222-2222-2222-222222222222"
	job = "/jobs/11111111-1111-1111-1111-111111111111/incidents"
	id  = "/incidents/11111111-1111-1111-1111-111111111111"
)

// server holds every job for Bob; its nil Service panics on any request that
// gets past a guard.
func server() *httptest.Server {
	b := uuid.MustParse(bob)
	h := NewHandler(nil, func(context.Context, uuid.UUID) (*uuid.UUID, bool, error) { return &b, true, nil },
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	mux := http.NewServeMux()
	h.Register(mux, auth.NewDevVerifier().Middleware)
	return httptest.NewServer(mux)
}

func TestRBAC(t *testing.T) {
	srv := server()
	defer srv.Close()
	cases := []struct {
		method, path, token string
		want                int
	}{
		{http.MethodPost, job, "truckwork-dev-customer", http.StatusForbidden},
		{http.MethodGet, job, "truckwork-dev-customer", http.StatusNotFound},
		{http.MethodGet, job, "truckwork-dev-driver-joe", http.StatusNotFound},
		{http.MethodPost, job, "truckwork-dev-driver-joe", http.StatusNotFound},
		{http.MethodPost, id + "/resolve", "truckwork-dev-driver-bob", http.StatusForbidden},
		{http.MethodPost, id + "/resolve", "truckwork-dev-customer", http.StatusForbidden},
		{http.MethodGet, "/incidents", "truckwork-dev-driver-bob", http.StatusForbidden},
		{http.MethodGet, "/incidents", "truckwork-dev-customer", http.StatusForbidden},
		{http.MethodGet, "/incidents?status=nope", "truckwork-dev-admin", http.StatusBadRequest},
		{http.MethodGet, id + "/photo", "", http.StatusUnauthorized},
		// Bob's own report, rejected on its content.
		{http.MethodPost, job, "truckwork-dev-driver-bob", http.StatusBadRequest},
	}
	for _, c := range cases {
		req, err := http.NewRequest(c.method, srv.URL+c.path, strings.NewReader(`{"kind":"nope"}`))
		if err != nil {
			t.Fatal(err)
		}
		if c.token != "" {
			req.Header.Set("Authorization", "Bearer "+c.token)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != c.want {
			t.Errorf("%s %s %s = %d, want %d", c.token, c.method, c.path, res.StatusCode, c.want)
		}
	}
}

func TestInvalidReport(t *testing.T) {
	cases := []struct {
		kind, note string
		valid      bool
	}{
		{"delay", "", true},
		{"breakdown", "tyre", true},
		{"site_closed", "", true},
		{"load_refused", "", true},
		{"other", "gate locked", true},
		{"other", "", false},
		{"", "", false},
		{"flood", "", false},
		{"delay", strings.Repeat("é", 500), true},
		{"delay", strings.Repeat("é", 501), false},
	}
	for _, c := range cases {
		if got := invalidReport(c.kind, c.note) == ""; got != c.valid {
			t.Errorf("%s/%d chars: valid = %v", c.kind, len(c.note), got)
		}
	}
}
