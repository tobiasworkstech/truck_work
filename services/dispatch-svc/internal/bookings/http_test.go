package bookings

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/tobiasworkstech/truck_work/pkg/auth"
)

// The Service is nil: every case is a rejection that must happen before it.
func TestRBACAndValidation(t *testing.T) {
	mux := http.NewServeMux()
	NewHandler(nil, slog.New(slog.NewTextHandler(io.Discard, nil))).Register(mux, auth.NewDevVerifier().Middleware)
	srv := httptest.NewServer(mux)
	defer srv.Close()

	const (
		admin    = "truckwork-dev-admin"
		driver   = "truckwork-dev-driver"
		customer = "truckwork-dev-customer"
		base     = "/booking-requests"
		one      = base + "/11111111-1111-1111-1111-111111111111"
	)
	ok := `"pickup":"A","dropoff":"B","requested_for":"2026-12-23T08:00:00Z"`
	long := strings.Repeat("x", 1001)
	cases := []struct {
		name, method, path, token, body string
		want                            int
	}{
		{"no token", "GET", base, "", "", 401},
		{"driver list", "GET", base, driver, "", 403},
		{"driver create", "POST", base, driver, `{` + ok + `}`, 403},
		{"customer approve", "POST", one + "/approve", customer, "", 403},
		{"customer decline", "POST", one + "/decline", customer, `{"reason":"x"}`, 403},
		{"driver withdraw", "POST", one + "/withdraw", driver, "", 403},
		{"staff withdraw", "POST", one + "/withdraw", admin, "", 403},
		{"missing fields", "POST", base, customer, `{}`, 400},
		{"staff needs customer_id", "POST", base, admin, `{` + ok + `}`, 400},
		{"half a coordinate", "POST", base, customer, `{` + ok + `,"pickup_lat":1}`, 400},
		{"long notes", "POST", base, customer, `{` + ok + `,"notes":"` + long + `"}`, 400},
		{"long material", "POST", base, customer, `{` + ok + `,"material":"` + long + `"}`, 400},
		{"bad status filter", "GET", base + "?status=nope", customer, "", 400},
		{"bad cursor", "GET", base + "?cursor=%21%21", customer, "", 400},
		{"bad id", "GET", base + "/nope", customer, "", 400},
		{"decline without reason", "POST", one + "/decline", admin, `{"reason":"  "}`, 400},
		{"approve half a pickup pin", "POST", one + "/approve", admin, `{"pickup_lat":1}`, 400},
		{"approve half a dropoff pin", "POST", one + "/approve", admin, `{"dropoff_lng":1}`, 400},
		{"approve pin out of range", "POST", one + "/approve", admin, `{"pickup_lat":91,"pickup_lng":1}`, 400},
		{"customer approve with pins", "POST", one + "/approve", customer, `{"pickup_lat":1,"pickup_lng":1}`, 403},
		{"approve bad body", "POST", one + "/approve", admin, `{`, 400},
	}
	for _, c := range cases {
		req, err := http.NewRequest(c.method, srv.URL+c.path, strings.NewReader(c.body))
		if err != nil {
			t.Fatal(err)
		}
		if c.token != "" {
			req.Header.Set("Authorization", "Bearer "+c.token)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		res.Body.Close()
		if res.StatusCode != c.want {
			t.Errorf("%s = %d, want %d", c.name, res.StatusCode, c.want)
		}
	}
}
