package orders

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/tobiasworkstech/truck_work/pkg/auth"
)

const haul = `"customer_id":"11111111-1111-1111-1111-111111111111","pickup":"A","dropoff":"B","loads_ordered":3`

func server() *httptest.Server {
	mux := http.NewServeMux()
	NewHandler(nil, slog.New(slog.NewTextHandler(io.Discard, nil))).Register(mux, auth.NewDevVerifier().Middleware, auth.NewDevVerifier().Middleware)
	return httptest.NewServer(mux)
}

func do(t *testing.T, srv *httptest.Server, method, path, token, body string) int {
	t.Helper()
	req, err := http.NewRequest(method, srv.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	return res.StatusCode
}

// The nil Service makes any request that gets past a guard panic.
func TestRBAC(t *testing.T) {
	srv := server()
	defer srv.Close()
	const id = "/11111111-1111-1111-1111-111111111111"
	staffOnly := []struct{ method, path string }{
		{http.MethodPost, "/orders"},
		{http.MethodPost, "/orders" + id + "/cancel"},
		{http.MethodPost, "/order-schedules"},
		{http.MethodGet, "/order-schedules"},
		{http.MethodPost, "/order-schedules" + id + "/pause"},
		{http.MethodPost, "/order-schedules" + id + "/resume"},
	}
	for _, rt := range staffOnly {
		for _, token := range []string{"truckwork-dev-driver", "truckwork-dev-customer"} {
			if code := do(t, srv, rt.method, rt.path, token, "{}"); code != http.StatusForbidden {
				t.Errorf("%s %s %s = %d, want 403", token, rt.method, rt.path, code)
			}
		}
	}
	for _, path := range []string{"/orders", "/orders" + id} {
		if code := do(t, srv, http.MethodGet, path, "truckwork-dev-driver", ""); code != http.StatusForbidden {
			t.Errorf("driver GET %s = %d, want 403", path, code)
		}
	}
}

func TestValidationOverHTTP(t *testing.T) {
	srv := server()
	defer srv.Close()
	const admin = "truckwork-dev-admin"
	for name, c := range map[string]struct{ method, path, body string }{
		"order body":     {http.MethodPost, "/orders", "{"},
		"order empty":    {http.MethodPost, "/orders", "{}"},
		"order status":   {http.MethodGet, "/orders?status=nope", ""},
		"order id":       {http.MethodGet, "/orders/nope", ""},
		"order cursor":   {http.MethodGet, "/orders?cursor=%21%21", ""},
		"schedule empty": {http.MethodPost, "/order-schedules", "{}"},
		"schedule id":    {http.MethodPost, "/order-schedules/nope/pause", ""},
	} {
		if code := do(t, srv, c.method, c.path, admin, c.body); code != http.StatusBadRequest {
			t.Errorf("%s = %d, want 400", name, code)
		}
	}
}

func TestHaulInvalid(t *testing.T) {
	lat := 91.0
	ok := Haul{CustomerID: uuid.New(), Pickup: "A", Dropoff: "B", LoadsOrdered: 1}
	for name, c := range map[string]struct {
		change func(*Haul)
		valid  bool
	}{
		"ok":            {func(*Haul) {}, true},
		"200 loads":     {func(h *Haul) { h.LoadsOrdered = 200 }, true},
		"0 loads":       {func(h *Haul) { h.LoadsOrdered = 0 }, false},
		"201 loads":     {func(h *Haul) { h.LoadsOrdered = 201 }, false},
		"no customer":   {func(h *Haul) { h.CustomerID = uuid.Nil }, false},
		"blank pickup":  {func(h *Haul) { h.Pickup = "  " }, false},
		"long material": {func(h *Haul) { h.Material = strings.Repeat("a", 101) }, false},
		"half a pin":    {func(h *Haul) { h.PickupLat = &lat }, false},
	} {
		h := ok
		c.change(&h)
		if got := h.invalid() == ""; got != c.valid {
			t.Errorf("%s: valid = %v", name, got)
		}
	}
}

func TestScheduleInvalid(t *testing.T) {
	ok := Schedule{
		Template: Haul{CustomerID: uuid.New(), Pickup: "A", Dropoff: "B", LoadsOrdered: 1},
		Weekdays: []int{5, 1, 5}, LocalTime: "07:30", Timezone: "Europe/London", StartDate: "2026-03-01",
	}
	for name, c := range map[string]struct {
		change func(*Schedule)
		valid  bool
	}{
		"ok":             {func(*Schedule) {}, true},
		"no weekdays":    {func(s *Schedule) { s.Weekdays = nil }, false},
		"weekday 0":      {func(s *Schedule) { s.Weekdays = []int{0} }, false},
		"weekday 8":      {func(s *Schedule) { s.Weekdays = []int{8} }, false},
		"time 7:30":      {func(s *Schedule) { s.LocalTime = "7:30" }, false},
		"time 24:00":     {func(s *Schedule) { s.LocalTime = "24:00" }, false},
		"no zone":        {func(s *Schedule) { s.Timezone = "" }, false},
		"server zone":    {func(s *Schedule) { s.Timezone = "Local" }, false},
		"unknown zone":   {func(s *Schedule) { s.Timezone = "Mars/Base" }, false},
		"bad start":      {func(s *Schedule) { s.StartDate = "01-03-2026" }, false},
		"end before":     {func(s *Schedule) { s.EndDate = "2026-02-01" }, false},
		"end same day":   {func(s *Schedule) { s.EndDate = "2026-03-01" }, true},
		"template wrong": {func(s *Schedule) { s.Template.Pickup = "" }, false},
	} {
		s := ok
		s.Weekdays = append([]int(nil), ok.Weekdays...)
		c.change(&s)
		if got := s.invalid() == ""; got != c.valid {
			t.Errorf("%s: valid = %v", name, got)
		}
	}
}

func TestLocalInstantAcrossDaylightSaving(t *testing.T) {
	cases := []struct {
		name, zone, day string
		hour, minute    int
		want            string
	}{
		{"winter", "America/Chicago", "2026-03-07", 7, 0, "2026-03-07T13:00:00Z"},
		{"summer", "America/Chicago", "2026-03-09", 7, 0, "2026-03-09T12:00:00Z"},
		// 02:30 does not exist on 8 March: it runs an hour later, 03:30 CDT.
		{"skipped", "America/Chicago", "2026-03-08", 2, 30, "2026-03-08T08:30:00Z"},
		// 01:30 happens twice on 1 November: one instant is taken.
		{"repeated", "America/Chicago", "2026-11-01", 1, 30, "2026-11-01T06:30:00Z"},
		{"skipped, east of UTC", "Europe/London", "2026-03-29", 1, 30, "2026-03-29T01:30:00Z"},
	}
	for _, c := range cases {
		loc, err := time.LoadLocation(c.zone)
		if err != nil {
			t.Fatal(err)
		}
		day, _ := time.Parse(dateLayout, c.day)
		if got := localInstant(day, c.hour, c.minute, loc).UTC().Format(time.RFC3339); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
}

func TestDueRuns(t *testing.T) {
	at := func(s string) time.Time {
		v, err := time.Parse(time.RFC3339, s)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	every := []int{1, 2, 3, 4, 5, 6, 7}
	base := Schedule{Weekdays: every, LocalTime: "07:00", Timezone: "America/Chicago",
		StartDate: "2026-03-01", CreatedAt: at("2026-03-01T00:00:00Z")}
	dates := func(s Schedule, now string) string {
		runs, err := dueRuns(s, at(now))
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, r := range runs {
			out = append(out, r.date.Format(dateLayout))
		}
		return strings.Join(out, ",")
	}
	cases := []struct {
		name   string
		change func(*Schedule)
		now    string
		want   string
	}{
		{"a day ahead", nil, "2026-03-03T13:30:00Z", "2026-03-03,2026-03-04"},
		{"not yet", nil, "2026-03-03T12:00:00Z", "2026-03-03"},
		{"long past", nil, "2026-03-03T15:00:00Z", "2026-03-04"},
		// 13:00Z the day before the clocks go forward: the next run, 12:00Z, is 23 h away.
		{"short day", nil, "2026-03-07T13:00:00Z", "2026-03-07,2026-03-08"},
		{"long day", nil, "2026-10-31T12:00:00Z", "2026-10-31"},
		{"other weekday", func(s *Schedule) { s.Weekdays = []int{1} }, "2026-03-03T13:00:00Z", ""},
		{"monday", func(s *Schedule) { s.Weekdays = []int{1} }, "2026-03-01T14:00:00Z", "2026-03-02"},
		{"before start", func(s *Schedule) { s.StartDate = "2026-03-10" }, "2026-03-03T13:00:00Z", ""},
		{"after end", func(s *Schedule) { s.EndDate = "2026-03-03" }, "2026-03-03T13:30:00Z", "2026-03-03"},
		{"made after today's time", func(s *Schedule) { s.CreatedAt = at("2026-03-03T13:10:00Z") }, "2026-03-03T13:30:00Z", "2026-03-04"},
	}
	for _, c := range cases {
		s := base
		if c.change != nil {
			c.change(&s)
		}
		if got := dates(s, c.now); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

func TestCancelWhy(t *testing.T) {
	for in, want := range map[string][2]string{
		"": {"", ""}, "weather": {"weather", ""}, "rained off": {"other", "rained off"},
	} {
		if got := cancelWhy(in); got.Reason != want[0] || got.Note != want[1] {
			t.Errorf("%q: %+v", in, got)
		}
	}
}
