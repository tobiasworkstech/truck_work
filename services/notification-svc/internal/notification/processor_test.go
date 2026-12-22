package notification

import (
	"context"
	"encoding/json"
	"testing"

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
