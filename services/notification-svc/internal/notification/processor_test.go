package notification

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/nats-io/nats.go/jetstream"

	"github.com/tobiasworkstech/truck_work/pkg/events"
)

type fakeMsg struct {
	jetstream.Msg
	data []byte
}

func (m fakeMsg) Data() []byte { return m.data }

// The processor has no router or store: reaching either one would panic.
func TestInvoiceWithoutAmountSendsNothing(t *testing.T) {
	for _, amount := range []float64{0, -10} {
		data, _ := json.Marshal(events.InvoiceCreated{InvoiceID: "i", CustomerID: "c", Amount: amount})
		env, _ := json.Marshal(events.Envelope{ID: "e", Type: events.SubjectInvoiceCreated, Data: data})
		if err := (&Processor{}).handleInvoiceCreated(context.Background(), fakeMsg{data: env}); err != nil {
			t.Errorf("amount %v: %v", amount, err)
		}
	}
}

func TestOfferText(t *testing.T) {
	at := time.Date(2026, 12, 22, 10, 15, 0, 0, time.UTC)
	got := offerText(events.JobOffered{Pickup: "A", Dropoff: "B", ExpiresAt: &at})
	if want := "New job offer. Pickup: A → B. Answer by 10:15 UTC"; got != want {
		t.Errorf("offerText = %q, want %q", got, want)
	}
}

// As above, a send would panic.
func TestExpiredOfferSendsNothing(t *testing.T) {
	past := time.Now().Add(-time.Minute)
	data, _ := json.Marshal(events.JobOffered{JobID: "j", DriverID: "d", ExpiresAt: &past})
	env, _ := json.Marshal(events.Envelope{ID: "e", Type: events.SubjectJobOffered, Data: data})
	if err := (&Processor{}).handleJobOffered(context.Background(), fakeMsg{data: env}); err != nil {
		t.Error(err)
	}
}

func TestReceiptText(t *testing.T) {
	got := receiptText(events.InvoicePaid{InvoiceID: "i", AmountCents: 30005})
	if want := "Receipt: invoice i for $300.05 is paid. Simulated payment, no real money moved."; got != want {
		t.Errorf("receiptText = %q", got)
	}
}

// As above, a send would panic.
func TestInvoicePaidWithoutCustomerSendsNothing(t *testing.T) {
	data, _ := json.Marshal(events.InvoicePaid{InvoiceID: "i", AmountCents: 100})
	env, _ := json.Marshal(events.Envelope{ID: "e", Type: events.SubjectInvoicePaid, Data: data})
	if err := (&Processor{}).handleInvoicePaid(context.Background(), fakeMsg{data: env}); err != nil {
		t.Error(err)
	}
}
