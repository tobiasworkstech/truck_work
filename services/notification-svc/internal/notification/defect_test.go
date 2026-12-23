package notification

import (
	"strings"
	"testing"

	"github.com/tobiasworkstech/truck_work/pkg/events"
)

func TestDefectText(t *testing.T) {
	got := defectText(events.TruckDefectReported{TruckName: "T-7", FailedCodes: []string{"brakes", "horn"}, InspectionID: "i-1"})
	for _, want := range []string{"T-7", "brakes, horn", "maintenance", "i-1"} {
		if !strings.Contains(got, want) {
			t.Errorf("%q lacks %q", got, want)
		}
	}
}
