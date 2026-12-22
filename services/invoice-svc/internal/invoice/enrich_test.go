package invoice

import "testing"

func f(v float64) *float64 { return &v }

func TestDistanceMiles(t *testing.T) {
	t.Run("nil receiver", func(t *testing.T) {
		var tv *TicketView
		if _, ok := tv.DistanceMiles(); ok {
			t.Error("nil TicketView should report no distance")
		}
	})
	t.Run("nil meters", func(t *testing.T) {
		tv := &TicketView{}
		if _, ok := tv.DistanceMiles(); ok {
			t.Error("missing RouteDistanceMeters should report no distance")
		}
	})
	t.Run("converts meters to miles", func(t *testing.T) {
		tv := &TicketView{RouteDistanceMeters: f(1609.344)}
		got, ok := tv.DistanceMiles()
		if !ok {
			t.Fatal("expected a distance")
		}
		if got < 0.999 || got > 1.001 {
			t.Errorf("1609.344m = %v miles, want ~1.0", got)
		}
	})
}

func TestDurationLabel(t *testing.T) {
	cases := []struct {
		name    string
		seconds *float64
		want    string
		ok      bool
	}{
		{"nil duration", nil, "", false},
		{"minutes only", f(90), "1m", true}, // 90s rounds to 1m
		{"hours only", f(7200), "2h", true}, // exactly 2h, 0m
		{"hours and minutes", f(3*3600 + 25*60), "3h 25m", true},
		{"rounds half second up", f(59.5), "1m", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tv := &TicketView{RouteDurationSeconds: tc.seconds}
			got, ok := tv.DurationLabel()
			if ok != tc.ok {
				t.Fatalf("ok = %v, want %v", ok, tc.ok)
			}
			if ok && got != tc.want {
				t.Errorf("DurationLabel = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestItoa(t *testing.T) {
	cases := map[int]string{0: "0", 7: "7", 42: "42", 100: "100", -5: "-5", -123: "-123"}
	for in, want := range cases {
		if got := itoa(in); got != want {
			t.Errorf("itoa(%d) = %q, want %q", in, got, want)
		}
	}
}

func TestFormatHelpers(t *testing.T) {
	if got := formatHM(2, 5); got != "2h 5m" {
		t.Errorf("formatHM(2,5) = %q, want \"2h 5m\"", got)
	}
	if got := formatH(4); got != "4h" {
		t.Errorf("formatH(4) = %q, want \"4h\"", got)
	}
	if got := formatM(30); got != "30m" {
		t.Errorf("formatM(30) = %q, want \"30m\"", got)
	}
}
