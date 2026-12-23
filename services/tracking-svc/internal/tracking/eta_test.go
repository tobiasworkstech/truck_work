package tracking

import (
	"context"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/tobiasworkstech/truck_work/pkg/auth"
)

func TestTarget(t *testing.T) {
	p, q := 1.0, 2.0
	a := JobAccess{PickupLat: &p, PickupLng: &p, DropoffLat: &q, DropoffLng: &q}
	for status, want := range map[string]string{
		"en_route": "pickup", "en_route_dropoff": "dropoff",
		"": "", "offered": "", "accepted": "", "on_site": "", "completed": "", "cancelled": "",
	} {
		a.Status = status
		name, _, _, ok := target(a)
		if name != want || ok != (want != "") {
			t.Errorf("%q: %q %v", status, name, ok)
		}
	}
	a.Status, a.PickupLat = "en_route", nil
	if _, _, _, ok := target(a); ok {
		t.Error("a place without coordinates has no estimate")
	}
}

func TestStraightLine(t *testing.T) {
	// 0.1 degree of latitude is 11.12 km; times 1.3 at 45 km/h.
	m, s := straightLine(41, -87, 41.1, -87)
	if math.Abs(m-14455) > 20 || math.Abs(s-1156.4) > 2 {
		t.Errorf("meters %.0f seconds %.1f", m, s)
	}
}

func TestDriveFallsBack(t *testing.T) {
	reply := `{"code":"Ok","routes":[{"distance":1234,"duration":99}]}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, reply)
	}))
	defer srv.Close()
	ctx := context.Background()
	if m, s, source := NewEstimator(srv.URL).drive(ctx, 41, -87, 41.1, -87); source != "osrm" || m != 1234 || s != 99 {
		t.Errorf("osrm: %v %v %s", m, s, source)
	}
	reply = `{"code":"NoRoute"}`
	if _, _, source := NewEstimator(srv.URL).drive(ctx, 41, -87, 41.1, -87); source != "estimate" {
		t.Errorf("no route: source %s", source)
	}
	for _, base := range []string{"", "http://127.0.0.1:9"} {
		if _, _, source := NewEstimator(base).drive(ctx, 41, -87, 41.1, -87); source != "estimate" {
			t.Errorf("%q: source %s", base, source)
		}
	}
}

func TestRBAC_ETA(t *testing.T) {
	mux := http.NewServeMux()
	NewHandler(nil, slog.New(slog.NewTextHandler(io.Discard, nil))).Register(mux, auth.NewDevVerifier().Middleware)
	srv := httptest.NewServer(mux)
	defer srv.Close()
	for _, c := range []struct {
		path, token string
		want        int
	}{
		{"/tracking/eta/11111111-1111-1111-1111-111111111111", "", http.StatusUnauthorized},
		{"/tracking/eta/nope", "truckwork-dev-admin", http.StatusBadRequest},
		{"/tracking/eta/nope", "truckwork-dev-driver", http.StatusBadRequest},
	} {
		req, _ := http.NewRequest(http.MethodGet, srv.URL+c.path, nil)
		if c.token != "" {
			req.Header.Set("Authorization", "Bearer "+c.token)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != c.want {
			t.Errorf("%s %q = %d, want %d", c.path, c.token, res.StatusCode, c.want)
		}
	}
}
