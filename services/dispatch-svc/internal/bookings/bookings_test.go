package bookings

import (
	"testing"
	"time"
)

func TestApproveInputJob(t *testing.T) {
	a, b, c, d := 1.0, 2.0, 3.0, 4.0
	asked := time.Date(2026, 12, 23, 8, 0, 0, 0, time.UTC)
	changed := asked.Add(time.Hour)
	val := func(p *float64) float64 {
		if p == nil {
			return 0
		}
		return *p
	}
	cases := []struct {
		name    string
		booking Booking
		in      ApproveInput
		pins    [4]float64
		at      time.Time
	}{
		{"nothing changed", Booking{RequestedFor: asked}, ApproveInput{}, [4]float64{}, asked},
		{"staff place pins", Booking{RequestedFor: asked},
			ApproveInput{ScheduledAt: &changed, PickupLat: &a, PickupLng: &b, DropoffLat: &c, DropoffLng: &d},
			[4]float64{1, 2, 3, 4}, changed},
		{"customer pins kept", Booking{RequestedFor: asked, PickupLat: &a, PickupLng: &b},
			ApproveInput{DropoffLat: &c, DropoffLng: &d}, [4]float64{1, 2, 3, 4}, asked},
		{"staff pins win", Booking{RequestedFor: asked, PickupLat: &a, PickupLng: &b},
			ApproveInput{PickupLat: &c, PickupLng: &d}, [4]float64{3, 4, 0, 0}, asked},
	}
	for _, tc := range cases {
		j := tc.in.job(tc.booking)
		got := [4]float64{val(j.PickupLat), val(j.PickupLng), val(j.DropoffLat), val(j.DropoffLng)}
		if got != tc.pins || !j.ScheduledAt.Equal(tc.at) {
			t.Errorf("%s = %v at %v, want %v at %v", tc.name, got, j.ScheduledAt, tc.pins, tc.at)
		}
	}
}
