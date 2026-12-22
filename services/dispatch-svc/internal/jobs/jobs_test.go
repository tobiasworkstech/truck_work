package jobs

import "testing"

func TestValidTransitionIncludesDriverAcceptanceFlow(t *testing.T) {
	tests := []struct {
		name string
		from Status
		to   Status
		want bool
	}{
		{name: "pending can be offered", from: StatusPending, to: StatusOffered, want: true},
		{name: "offered can be accepted", from: StatusOffered, to: StatusAccepted, want: true},
		{name: "offered can be rejected", from: StatusOffered, to: StatusRejected, want: true},
		{name: "accepted can start en route", from: StatusAccepted, to: StatusEnRoute, want: true},
		{name: "offered cannot skip to en route", from: StatusOffered, to: StatusEnRoute, want: false},
		{name: "rejected is terminal", from: StatusRejected, to: StatusAccepted, want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := validTransition(tt.from, tt.to); got != tt.want {
				t.Fatalf("validTransition(%q, %q) = %v, want %v", tt.from, tt.to, got, tt.want)
			}
		})
	}
}
