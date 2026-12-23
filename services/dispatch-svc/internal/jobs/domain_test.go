package jobs

import (
	"testing"

	"github.com/tobiasworkstech/truck_work/pkg/cursor"
)

// validTransition is the job FSM. This matrix locks down the legal and
// illegal edges so a future refactor of the switch can't silently open a
// path (e.g. pending → completed) or close a shipped one.
func TestValidTransitionMatrix(t *testing.T) {
	legal := map[Status][]Status{
		StatusPending:        {StatusOffered, StatusCancelled},
		StatusAssigned:       {StatusAccepted, StatusRejected, StatusCancelled, StatusEnRoute},
		StatusOffered:        {StatusAccepted, StatusRejected, StatusCancelled},
		StatusAccepted:       {StatusEnRoute, StatusCancelled},
		StatusEnRoute:        {StatusOnSite, StatusCancelled},
		StatusOnSite:         {StatusEnRouteDropoff, StatusCompleted, StatusCancelled},
		StatusEnRouteDropoff: {StatusCompleted, StatusCancelled},
		StatusRejected:       {StatusCancelled},
	}
	all := []Status{
		StatusPending, StatusAssigned, StatusOffered, StatusAccepted, StatusRejected,
		StatusEnRoute, StatusOnSite, StatusEnRouteDropoff, StatusCompleted, StatusCancelled,
	}

	allowed := func(from, to Status) bool {
		for _, s := range legal[from] {
			if s == to {
				return true
			}
		}
		return false
	}

	for _, from := range all {
		for _, to := range all {
			want := from == to || allowed(from, to)
			if got := validTransition(from, to); got != want {
				t.Errorf("validTransition(%q, %q) = %v, want %v", from, to, got, want)
			}
		}
	}
}

// Completed and cancelled are final; a rejected job can only be called off
// here (offering it again goes through assign).
func TestTerminalStatusesHaveNoExits(t *testing.T) {
	for _, terminal := range []Status{StatusCompleted, StatusRejected, StatusCancelled} {
		for _, to := range []Status{StatusPending, StatusEnRoute, StatusCompleted, StatusAccepted} {
			if to == terminal {
				continue // self-transition is allowed (no-op)
			}
			if validTransition(terminal, to) {
				t.Errorf("terminal %q should not transition to %q", terminal, to)
			}
		}
	}
}

func TestStatusValid(t *testing.T) {
	for _, s := range []Status{
		StatusPending, StatusAssigned, StatusOffered, StatusAccepted, StatusRejected,
		StatusEnRoute, StatusOnSite, StatusEnRouteDropoff, StatusCompleted, StatusCancelled,
	} {
		if !s.Valid() {
			t.Errorf("Status(%q).Valid() = false, want true", s)
		}
	}
	for _, s := range []Status{"", "bogus", "EN_ROUTE", "done"} {
		if Status(s).Valid() {
			t.Errorf("Status(%q).Valid() = true, want false", s)
		}
	}
}

func TestValidCoord(t *testing.T) {
	f := func(v float64) *float64 { return &v }
	cases := []struct {
		name     string
		lat, lng *float64
		want     bool
	}{
		{"both nil is allowed", nil, nil, true},
		{"lat without lng", f(10), nil, false},
		{"lng without lat", nil, f(10), false},
		{"in range", f(40.7), f(-74.0), true},
		{"lat too high", f(91), f(0), false},
		{"lat too low", f(-91), f(0), false},
		{"lng too high", f(0), f(181), false},
		{"lng too low", f(0), f(-181), false},
		{"boundaries inclusive", f(90), f(180), true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := validCoord(tc.lat, tc.lng); got != tc.want {
				t.Errorf("validCoord = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestNullableCursorHelpers(t *testing.T) {
	if nullableTime(cursor.Cursor{}) != nil {
		t.Error("nullableTime(empty) should be nil for the IS NULL branch")
	}
	if nullableID(cursor.Cursor{}) != nil {
		t.Error("nullableID(empty) should be nil for the IS NULL branch")
	}
}
