package jobs

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/tobiasworkstech/truck_work/pkg/auth"
)

func TestWhyValidation(t *testing.T) {
	cases := []struct {
		name  string
		why   Why
		codes []string
		ok    bool
	}{
		{"empty", Why{}, rejectReasons, true},
		{"reject code", Why{Reason: "too_far"}, rejectReasons, true},
		{"cancel code is no reject code", Why{Reason: "weather"}, rejectReasons, false},
		{"cancel code", Why{Reason: "weather"}, cancelReasons, true},
		{"system code", Why{Reason: "offer_expired"}, cancelReasons, false},
		{"500 runes", Why{Note: strings.Repeat("é", 500)}, cancelReasons, true},
		{"501 runes", Why{Note: strings.Repeat("é", 501)}, cancelReasons, false},
	}
	for _, c := range cases {
		if got := c.why.invalid(c.codes) == ""; got != c.ok {
			t.Errorf("%s: valid = %v, want %v", c.name, got, c.ok)
		}
	}
}

func TestSweepInterval(t *testing.T) {
	for ttl, want := range map[time.Duration]time.Duration{
		15 * time.Minute: 30 * time.Second,
		40 * time.Second: 10 * time.Second,
		time.Millisecond: 100 * time.Millisecond,
	} {
		if got := sweepInterval(ttl); got != want {
			t.Errorf("sweepInterval(%v) = %v, want %v", ttl, got, want)
		}
	}
}

func TestVisibleTimeline(t *testing.T) {
	me, other := uuid.New(), uuid.New()
	evs := []TimelineEvent{
		{From: "", To: StatusPending},
		{From: StatusPending, To: StatusOffered, DriverID: &other},
		{From: StatusOffered, To: StatusRejected, DriverID: &other, Reason: "too_far", Note: "secret"},
		{From: StatusRejected, To: StatusOffered, DriverID: &me},
		{From: StatusOffered, To: StatusPending, DriverID: &me, Reason: "offer_expired"},
		{From: StatusPending, To: StatusOffered, DriverID: &me},
		{From: StatusOffered, To: StatusAccepted, DriverID: &me},
		{From: StatusAccepted, To: StatusCancelled, DriverID: &me, Reason: "weather", Note: "secret"},
	}
	to := func(c *auth.Claims) string {
		var out []string
		for _, e := range visibleTimeline(evs, c) {
			out = append(out, string(e.To))
		}
		return strings.Join(out, ",")
	}
	claims := func(role string) *auth.Claims {
		c := &auth.Claims{Subject: me.String()}
		c.RealmAccess.Roles = []string{role}
		return c
	}
	if got := len(visibleTimeline(evs, nil)); got != len(evs) {
		t.Errorf("auth off sees %d rows", got)
	}
	if got := len(visibleTimeline(evs, claims("dispatcher"))); got != len(evs) {
		t.Errorf("staff sees %d rows", got)
	}
	if got, want := to(claims("driver")), "pending,offered,pending,offered,accepted,cancelled"; got != want {
		t.Errorf("driver sees %s, want %s", got, want)
	}
	if got, want := to(claims("customer")), "pending,accepted,cancelled"; got != want {
		t.Errorf("customer sees %s, want %s", got, want)
	}
	for _, e := range visibleTimeline(evs, claims("customer")) {
		if e.DriverID != nil || e.Note != "" || (e.Reason != "" && e.To != StatusCancelled) {
			t.Errorf("customer row leaks: %+v", e)
		}
	}
	if evs[7].Note != "secret" || evs[7].DriverID == nil {
		t.Error("filtering changed the input")
	}
}

func TestReasonValidationAndTimelineRBAC(t *testing.T) {
	srv := newTestServer()
	defer srv.Close()
	id := "/jobs/11111111-1111-1111-1111-111111111111"
	long := strings.Repeat("x", 501)
	cases := []struct {
		name, method, path, token, body string
		want                            int
	}{
		{"unknown reject code", "POST", id + "/reject", "truckwork-dev-driver", `{"reason":"bored"}`, 400},
		{"long reject note", "POST", id + "/reject", "truckwork-dev-driver", `{"note":"` + long + `"}`, 400},
		{"malformed reject body", "POST", id + "/reject", "truckwork-dev-driver", `{`, 400},
		{"unknown cancel code", "POST", id + "/status", "truckwork-dev-admin", `{"status":"cancelled","reason":"too_far"}`, 400},
		{"long cancel note", "POST", id + "/status", "truckwork-dev-admin", `{"status":"cancelled","note":"` + long + `"}`, 400},
		{"customer reject", "POST", id + "/reject", "truckwork-dev-customer", ``, 403},
		{"timeline without token", "GET", id + "/timeline", "", ``, 401},
		{"timeline bad id", "GET", "/jobs/nope/timeline", "truckwork-dev-admin", ``, 400},
	}
	for _, c := range cases {
		if got := do(t, srv, c.method, c.path, c.token, c.body); got != c.want {
			t.Errorf("%s = %d, want %d", c.name, got, c.want)
		}
	}
}
