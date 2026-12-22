package tracking

import (
	"testing"

	"github.com/google/uuid"
)

func zone(id uuid.UUID, label string) Zone { return Zone{ID: id, Label: label} }

func TestDiffZones(t *testing.T) {
	a, b, c := uuid.New(), uuid.New(), uuid.New()

	t.Run("entered a fresh zone", func(t *testing.T) {
		entered, exited := diffZones([]Zone{zone(a, "A")}, nil)
		if len(entered) != 1 || entered[0].ID != a {
			t.Errorf("entered = %v, want [A]", entered)
		}
		if len(exited) != 0 {
			t.Errorf("exited = %v, want []", exited)
		}
	})

	t.Run("exited the only zone", func(t *testing.T) {
		entered, exited := diffZones(nil, []uuid.UUID{a})
		if len(entered) != 0 {
			t.Errorf("entered = %v, want []", entered)
		}
		if len(exited) != 1 || exited[0] != a {
			t.Errorf("exited = %v, want [A]", exited)
		}
	})

	t.Run("simultaneous enter and exit", func(t *testing.T) {
		// previously in {a,b}, now in {b,c}: entered c, exited a.
		entered, exited := diffZones([]Zone{zone(b, "B"), zone(c, "C")}, []uuid.UUID{a, b})
		if len(entered) != 1 || entered[0].ID != c {
			t.Errorf("entered = %v, want [C]", entered)
		}
		if len(exited) != 1 || exited[0] != a {
			t.Errorf("exited = %v, want [A]", exited)
		}
	})

	t.Run("no change yields no events", func(t *testing.T) {
		entered, exited := diffZones([]Zone{zone(a, "A")}, []uuid.UUID{a})
		if len(entered) != 0 || len(exited) != 0 {
			t.Errorf("entered=%v exited=%v, want both empty", entered, exited)
		}
	})
}

func TestSameZoneSet(t *testing.T) {
	a, b := uuid.New(), uuid.New()
	if !sameZoneSet([]Zone{zone(a, "A"), zone(b, "B")}, []uuid.UUID{b, a}) {
		t.Error("sameZoneSet should be order-independent")
	}
	if sameZoneSet([]Zone{zone(a, "A")}, []uuid.UUID{a, b}) {
		t.Error("different sizes must not be equal")
	}
	if sameZoneSet([]Zone{zone(a, "A")}, []uuid.UUID{b}) {
		t.Error("disjoint sets must not be equal")
	}
	if !sameZoneSet(nil, nil) {
		t.Error("two empty sets should be equal")
	}
}

func TestZoneIDs(t *testing.T) {
	a, b := uuid.New(), uuid.New()
	got := zoneIDs([]Zone{zone(a, "A"), zone(b, "B")})
	if len(got) != 2 || got[0] != a || got[1] != b {
		t.Errorf("zoneIDs = %v, want [%v %v]", got, a, b)
	}
	if len(zoneIDs(nil)) != 0 {
		t.Error("zoneIDs(nil) should be empty")
	}
}
