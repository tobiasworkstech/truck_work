package jobs

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/tobiasworkstech/truck_work/pkg/auth"
)

func TestRBAC_Stage2JobRoutes(t *testing.T) {
	srv := newTestServer()
	defer srv.Close()
	const id = "/jobs/11111111-1111-1111-1111-111111111111"
	routes := []struct{ method, path string }{
		{http.MethodPost, id + "/reassign"},
		{http.MethodGet, id + "/detention"},
		{http.MethodGet, id + "/suggested-drivers"},
	}
	for _, rt := range routes {
		for _, token := range []string{"truckwork-dev-driver", "truckwork-dev-customer"} {
			if code := do(t, srv, rt.method, rt.path, token, `{}`); code != http.StatusForbidden {
				t.Errorf("%s %s %s = %d, want 403", token, rt.method, rt.path, code)
			}
		}
		if code := do(t, srv, rt.method, rt.path, "", ""); code != http.StatusUnauthorized {
			t.Errorf("no token %s = %d, want 401", rt.path, code)
		}
	}
}

func TestValidation_Reassign(t *testing.T) {
	srv := newTestServer()
	defer srv.Close()
	const path = "/jobs/11111111-1111-1111-1111-111111111111/reassign"
	const driver = `"driver_id":"22222222-2222-2222-2222-222222222222"`
	for name, body := range map[string]string{
		"no body":      "",
		"no driver":    `{"reason":"breakdown"}`,
		"no reason":    `{` + driver + `}`,
		"blank reason": `{` + driver + `,"reason":"   "}`,
		"long reason":  `{` + driver + `,"reason":"` + strings.Repeat("a", 501) + `"}`,
	} {
		if code := do(t, srv, http.MethodPost, path, "truckwork-dev-admin", body); code != http.StatusBadRequest {
			t.Errorf("%s = %d, want 400", name, code)
		}
	}
}

func TestUnderWay(t *testing.T) {
	want := map[Status]bool{StatusAccepted: true, StatusEnRoute: true, StatusOnSite: true, StatusEnRouteDropoff: true}
	for _, s := range []Status{StatusPending, StatusAssigned, StatusOffered, StatusAccepted, StatusRejected,
		StatusEnRoute, StatusOnSite, StatusEnRouteDropoff, StatusCompleted, StatusCancelled} {
		if underWay(s) != want[s] {
			t.Errorf("underWay(%s) = %v", s, !want[s])
		}
	}
}

func TestDetentionCharge(t *testing.T) {
	me := uuid.New()
	now := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	ago := func(d time.Duration) time.Time { return now.Add(-d) }
	rates := DetentionRates{FreeMinutes: 30, CustomerCentsPerHr: 6000, DriverCentsPerHr: 100}
	cases := []struct {
		name             string
		visits           []visit
		onSite, billable int
		customer, driver int64
		running          bool
	}{
		{"never on site", nil, 0, 0, 0, 0, false},
		{"inside allowance", []visit{{me, ago(30 * time.Minute), now}}, 30, 0, 0, 0, false},
		{"one second over rounds up", []visit{{me, ago(30*time.Minute + time.Second), now}}, 31, 1, 100, 2, false},
		{"visits add up", []visit{{me, ago(3 * time.Hour), ago(2 * time.Hour)}, {me, ago(time.Hour), ago(30 * time.Minute)}}, 90, 60, 6000, 100, false},
		{"still waiting", []visit{{me, ago(45 * time.Minute), time.Time{}}}, 45, 15, 1500, 25, true},
	}
	for _, c := range cases {
		d := rates.charge(c.visits, me, now)
		if d.OnSiteMinutes != c.onSite || d.BillableMinutes != c.billable || d.CustomerCents != c.customer ||
			d.DriverCents != c.driver || d.Running != c.running || d.FreeMinutes != 30 {
			t.Errorf("%s: %+v", c.name, d)
		}
	}
	// Half a cent rounds up, less rounds down: 1 min at 90 and at 89 cents/h.
	one := []visit{{me, ago(time.Minute), now}}
	if got := (DetentionRates{CustomerCentsPerHr: 90}).charge(one, me, now).CustomerCents; got != 2 {
		t.Errorf("1.5 cents = %d, want 2", got)
	}
	if got := (DetentionRates{CustomerCentsPerHr: 89}).charge(one, me, now).CustomerCents; got != 1 {
		t.Errorf("1.48 cents = %d, want 1", got)
	}
}

// The driver is suggested only their own waiting; the customer's covers all.
func TestDetentionChargePerDriver(t *testing.T) {
	now := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	ago := func(d time.Duration) time.Time { return now.Add(-d) }
	first, second, third := uuid.New(), uuid.New(), uuid.New()
	rates := DetentionRates{FreeMinutes: 30, CustomerCentsPerHr: 6000, DriverCentsPerHr: 3000}
	visits := []visit{
		{first, ago(3 * time.Hour), ago(2 * time.Hour)}, // 60 min
		{second, ago(time.Hour), ago(20 * time.Minute)}, // 40 min
	}
	cases := []struct {
		name     string
		driver   uuid.UUID
		billable int
		cents    int64
	}{
		{"the driver who completed", second, 10, 500},
		{"the driver who was removed", first, 30, 1500},
		{"a driver who never waited", third, 0, 0},
	}
	for _, c := range cases {
		d := rates.charge(visits, c.driver, now)
		if d.OnSiteMinutes != 100 || d.BillableMinutes != 70 || d.CustomerCents != 7000 ||
			d.DriverBillableMinutes != c.billable || d.DriverCents != c.cents {
			t.Errorf("%s: %+v", c.name, d)
		}
	}
}

func TestRankDrivers(t *testing.T) {
	m := func(v float64) *float64 { return &v }
	ds := []SuggestedDriver{
		{Name: "off duty, near", DistanceMeters: m(1)},
		{Name: "busy", OnDuty: true, ActiveJobs: 1, DistanceMeters: m(1)},
		{Name: "no position", OnDuty: true},
		{Name: "far", OnDuty: true, DistanceMeters: m(5000)},
		{Name: "near", OnDuty: true, DistanceMeters: m(100)},
	}
	rankDrivers(ds)
	var got []string
	for _, d := range ds {
		got = append(got, d.Name)
	}
	if want := "near,far,no position,busy,off duty, near"; strings.Join(got, ",") != want {
		t.Errorf("order = %v", got)
	}
}

func TestVisibleTimelineHidesReassignReason(t *testing.T) {
	bob := uuid.MustParse("22222222-2222-2222-2222-222222222222")
	evs := []TimelineEvent{{From: StatusEnRoute, To: StatusOffered, DriverID: &bob, Reason: reasonReassigned, Note: "about someone else"}}
	driver := &auth.Claims{Subject: bob.String()}
	driver.RealmAccess.Roles = []string{"driver"}
	if got := visibleTimeline(evs, driver); len(got) != 1 || got[0].Note != "" {
		t.Errorf("driver sees %+v", got)
	}
	customer := &auth.Claims{Subject: "x"}
	customer.RealmAccess.Roles = []string{"customer"}
	if got := visibleTimeline(evs, customer); len(got) != 0 {
		t.Errorf("customer sees %+v", got)
	}
}
