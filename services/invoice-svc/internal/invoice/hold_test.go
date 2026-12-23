package invoice

import (
	"testing"

	"github.com/tobiasworkstech/truck_work/pkg/payments"
)

func TestApplyDispute(t *testing.T) {
	for _, c := range []struct {
		status      string
		open        bool
		held, shown bool
	}{
		{StatusPending, true, true, true},
		{StatusDraft, true, true, true},
		{"payment_returned", true, true, true},
		{payments.StatusProcessing, true, false, true},
		{payments.StatusPaid, true, false, true},
		{StatusPending, false, false, false},
	} {
		inv := Invoice{Status: c.status}
		inv.applyDispute(c.open)
		if inv.OnHold != c.held || inv.Disputed != c.shown {
			t.Errorf("%s open=%v: held=%v disputed=%v", c.status, c.open, inv.OnHold, inv.Disputed)
		}
	}
	inv := Invoice{Status: StatusPending}
	inv.applyDispute(true)
	inv.hideFromCustomer()
	if inv.Disputed || !inv.OnHold {
		t.Errorf("customer sees %+v", inv)
	}
}
