package tickets

import (
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestStatusValid(t *testing.T) {
	for _, s := range []Status{StatusPending, StatusInProgress, StatusCompleted} {
		if !s.Valid() {
			t.Errorf("Status(%q).Valid() = false, want true", s)
		}
	}
	for _, s := range []Status{"", "done", "PENDING", "open"} {
		if Status(s).Valid() {
			t.Errorf("Status(%q).Valid() = true, want false", s)
		}
	}
}

func TestRouteAccessorsNilSafe(t *testing.T) {
	if routeDistance(nil) != nil {
		t.Error("routeDistance(nil) should be nil")
	}
	if routeDuration(nil) != nil {
		t.Error("routeDuration(nil) should be nil")
	}
	if routeSource(nil) != "" {
		t.Error("routeSource(nil) should be empty")
	}
	if routeProfile(nil) != "" {
		t.Error("routeProfile(nil) should be empty")
	}
	if routeComputedAt(nil) != nil {
		t.Error("routeComputedAt(nil) should be nil")
	}
}

func TestRouteAccessorsExtractValues(t *testing.T) {
	now := time.Now().UTC()
	re := &RouteEstimate{
		DistanceMeters:  1234.5,
		DurationSeconds: 678.9,
		Source:          "osrm",
		Profile:         "driving",
		ComputedAt:      now,
	}
	if d := routeDistance(re); d == nil || *d != 1234.5 {
		t.Errorf("routeDistance = %v, want 1234.5", d)
	}
	if d := routeDuration(re); d == nil || *d != 678.9 {
		t.Errorf("routeDuration = %v, want 678.9", d)
	}
	if routeSource(re) != "osrm" {
		t.Errorf("routeSource = %q, want osrm", routeSource(re))
	}
	if routeProfile(re) != "driving" {
		t.Errorf("routeProfile = %q, want driving", routeProfile(re))
	}
	if ts := routeComputedAt(re); ts == nil || !ts.Equal(now) {
		t.Errorf("routeComputedAt = %v, want %v", ts, now)
	}
}

func TestPhotoURLsAreRelative(t *testing.T) {
	id := uuid.MustParse("11111111-2222-3333-4444-555555555555")
	got := photoURLs(Ticket{ID: id, PhotoKeys: []string{"a", "b"}})
	want := []string{
		"/api/tickets/tickets/11111111-2222-3333-4444-555555555555/photos/0",
		"/api/tickets/tickets/11111111-2222-3333-4444-555555555555/photos/1",
	}
	if !slices.Equal(got, want) {
		t.Errorf("photoURLs = %v, want %v", got, want)
	}
}
