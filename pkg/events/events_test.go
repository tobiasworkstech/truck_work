package events

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/google/uuid"
)

// newEnvelope is the single chokepoint every published event flows
// through, so its output shape is effectively the wire contract.
func TestNewEnvelopeShape(t *testing.T) {
	payload := JobCreated{JobID: "job-1", CustomerID: "cust-1", Pickup: "A", Dropoff: "B"}

	id, body, err := newEnvelope(context.Background(), "dispatch-svc", SubjectJobCreated, payload)
	if err != nil {
		t.Fatalf("newEnvelope error: %v", err)
	}
	if id == uuid.Nil {
		t.Error("newEnvelope returned nil id")
	}

	var env Envelope
	if err := json.Unmarshal(body, &env); err != nil {
		t.Fatalf("envelope did not round-trip through JSON: %v", err)
	}
	if env.ID != id.String() {
		t.Errorf("envelope.ID = %q, want %q", env.ID, id.String())
	}
	if env.Type != SubjectJobCreated {
		t.Errorf("envelope.Type = %q, want %q", env.Type, SubjectJobCreated)
	}
	if env.Source != "dispatch-svc" {
		t.Errorf("envelope.Source = %q, want dispatch-svc", env.Source)
	}
	if env.SpecVersion != "1.0" {
		t.Errorf("envelope.SpecVersion = %q, want 1.0", env.SpecVersion)
	}
	if env.Time.IsZero() {
		t.Error("envelope.Time is zero, want a publish timestamp")
	}

	var data JobCreated
	if err := json.Unmarshal(env.Data, &data); err != nil {
		t.Fatalf("envelope.Data did not unmarshal back to payload: %v", err)
	}
	if data != payload {
		t.Errorf("payload round-trip = %+v, want %+v", data, payload)
	}
}

// Without an active span the trace fields must stay omitted so old
// consumers and outbox rows keep parsing.
func TestNewEnvelopeOmitsEmptyTraceContext(t *testing.T) {
	_, body, err := newEnvelope(context.Background(), "svc", SubjectJobCreated, JobCreated{})
	if err != nil {
		t.Fatalf("newEnvelope error: %v", err)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(body, &raw); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if _, ok := raw["traceparent"]; ok {
		t.Error("traceparent present with no active span, want omitted")
	}
}

func TestNewEnvelopeRejectsUnmarshalablePayload(t *testing.T) {
	// A channel cannot be JSON-encoded; newEnvelope must surface the error.
	if _, _, err := newEnvelope(context.Background(), "svc", "x", make(chan int)); err == nil {
		t.Error("newEnvelope with unmarshalable payload = nil error, want error")
	}
}
