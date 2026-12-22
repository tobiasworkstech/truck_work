// Trace-context propagation across the NATS hop.
//
// Spans break at every `js.Publish` because NATS messages don't auto-
// carry the W3C `traceparent` the way an HTTP middleware would. We
// pack the trace context onto the envelope itself (so it survives
// the outbox round-trip and the drainer's async publish), then the
// consumer extracts it before starting its own span — giving Tempo a
// continuous chain from the originating HTTP handler all the way
// through to the downstream side effects.

package events

import (
	"context"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
)

// injectTraceContext copies the W3C trace headers from the active
// span (if any) onto the envelope. Called by newEnvelope so every
// publish path (Publish + PublishWithTx) gets the same shape.
func injectTraceContext(ctx context.Context, env *Envelope) {
	if !trace.SpanContextFromContext(ctx).IsValid() {
		return
	}
	carrier := propagation.MapCarrier{}
	otel.GetTextMapPropagator().Inject(ctx, carrier)
	env.TraceParent = carrier["traceparent"]
	env.TraceState = carrier["tracestate"]
}

// ExtractContext returns a context whose active "remote parent" is
// the span the publisher had open when it enqueued the envelope.
// When the envelope predates traceparent (old outbox rows) the
// input ctx is returned unchanged.
func ExtractContext(ctx context.Context, env Envelope) context.Context {
	if env.TraceParent == "" {
		return ctx
	}
	carrier := propagation.MapCarrier{"traceparent": env.TraceParent}
	if env.TraceState != "" {
		carrier["tracestate"] = env.TraceState
	}
	return otel.GetTextMapPropagator().Extract(ctx, carrier)
}

// StartConsumeSpan extracts the publisher's trace context from the
// envelope and starts a `consume <subject>` span with kind=consumer.
// Pass the consuming service's tracer name (typically the service
// name) so Tempo's service-map view groups spans by service.
//
// Usage:
//
//	ctx, span := events.StartConsumeSpan(ctx, env, "ticket-svc")
//	defer span.End()
func StartConsumeSpan(ctx context.Context, env Envelope, tracerName string) (context.Context, trace.Span) {
	ctx = ExtractContext(ctx, env)
	tr := otel.Tracer(tracerName)
	return tr.Start(ctx, "consume "+env.Type, trace.WithSpanKind(trace.SpanKindConsumer))
}
