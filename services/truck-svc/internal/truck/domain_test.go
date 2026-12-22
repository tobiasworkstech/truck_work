package truck

import "testing"

// The truck FSM, locked down as a full legal/illegal matrix (same
// shape as the jobs FSM test). A new status or transition MUST extend
// this matrix.
func TestValidTransitionMatrix(t *testing.T) {
	statuses := []string{StatusAvailable, StatusInUse, StatusMaintenance, StatusRetired}
	allowed := func(from, to string) bool {
		switch {
		case from == StatusAvailable && (to == StatusInUse || to == StatusMaintenance || to == StatusRetired):
			return true
		case from == StatusInUse && (to == StatusAvailable || to == StatusMaintenance):
			return true
		case from == StatusMaintenance && (to == StatusAvailable || to == StatusRetired):
			return true
		}
		return false
	}
	for _, from := range statuses {
		for _, to := range statuses {
			want := from == to || allowed(from, to)
			if got := validTransition(from, to); got != want {
				t.Errorf("validTransition(%q, %q) = %v, want %v", from, to, got, want)
			}
		}
	}
}

// retired is terminal — nothing leaves it.
func TestRetiredIsTerminal(t *testing.T) {
	for _, to := range []string{StatusAvailable, StatusInUse, StatusMaintenance} {
		if validTransition(StatusRetired, to) {
			t.Errorf("validTransition(retired, %q) = true, want false", to)
		}
	}
}

// in_use trucks can't be retired directly — they must come off a job
// (available) or into the shop (maintenance) first.
func TestInUseCannotRetireDirectly(t *testing.T) {
	if validTransition(StatusInUse, StatusRetired) {
		t.Error("validTransition(in_use, retired) = true, want false")
	}
}

func TestValidStatus(t *testing.T) {
	for _, s := range []string{StatusAvailable, StatusInUse, StatusMaintenance, StatusRetired} {
		if !validStatus(s) {
			t.Errorf("validStatus(%q) = false, want true", s)
		}
	}
	for _, s := range []string{"", "AVAILABLE", "parked", "scrapped"} {
		if validStatus(s) {
			t.Errorf("validStatus(%q) = true, want false", s)
		}
	}
}
