// Package tracing wires services up to an OpenTelemetry collector via OTLP
// gRPC. The collector forwards to Tempo (see deploy/otel and deploy/tempo).
//
// Activation is purely env-driven so the same binary works with tracing on
// or off without a config bump:
//
//	OTEL_EXPORTER_OTLP_ENDPOINT  e.g. "otel-collector:4317" or
//	                             "host.docker.internal:4317". Empty disables
//	                             tracing — Init returns a no-op shutdown.
//	OTEL_SERVICE_NAME            overrides the service name passed to Init.
//	OTEL_TRACES_SAMPLER_ARG      0.0–1.0 sampling ratio (default 1.0 in dev).
//
// The exporter uses insecure gRPC because every dev deployment sits on the
// docker network or localhost; flip TLS on when the collector is remote.
package tracing

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"time"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.26.0"
)

// Shutdown flushes any pending spans and closes the exporter. Safe to call
// even when Init was a no-op (returns a no-op closer in that case).
type Shutdown func(context.Context) error

// Init installs a global TracerProvider that batches spans to the OTLP
// collector. If OTEL_EXPORTER_OTLP_ENDPOINT is unset, it returns a no-op
// shutdown and leaves the global provider untouched — callers can wrap
// handlers in otelhttp.NewHandler unconditionally; spans just go nowhere.
func Init(ctx context.Context, serviceName string) (Shutdown, error) {
	endpoint := os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT")
	if endpoint == "" {
		return func(context.Context) error { return nil }, nil
	}
	if override := os.Getenv("OTEL_SERVICE_NAME"); override != "" {
		serviceName = override
	}

	exp, err := otlptracegrpc.New(ctx,
		otlptracegrpc.WithEndpoint(endpoint),
		otlptracegrpc.WithInsecure(),
		otlptracegrpc.WithTimeout(5*time.Second),
	)
	if err != nil {
		return nil, fmt.Errorf("otlp exporter: %w", err)
	}

	// Skip resource.Default() — it pins schema URL 1.40.0 while our semconv
	// import is 1.26.0, and resource.Merge refuses cross-version unions. A
	// schemaless resource with just service.name is enough for Tempo + the
	// trace→logs jump (which only cares about service.name).
	res := resource.NewSchemaless(semconv.ServiceName(serviceName))

	tp := sdktrace.NewTracerProvider(
		sdktrace.WithBatcher(exp),
		sdktrace.WithResource(res),
		sdktrace.WithSampler(sampler()),
	)
	otel.SetTracerProvider(tp)
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(
		propagation.TraceContext{}, propagation.Baggage{},
	))

	return tp.Shutdown, nil
}

// WrapHandler installs the standard otelhttp instrumentation with a span
// name that includes the request method and URL path (e.g. "GET /jobs"),
// which is much more useful in the Tempo UI than the default "http.server".
// Use this instead of calling otelhttp.NewHandler directly so every service
// gets the same naming scheme.
func WrapHandler(h http.Handler) http.Handler {
	return otelhttp.NewHandler(h, "http.server",
		otelhttp.WithSpanNameFormatter(func(_ string, r *http.Request) string {
			return r.Method + " " + r.URL.Path
		}),
	)
}

func sampler() sdktrace.Sampler {
	if s := os.Getenv("OTEL_TRACES_SAMPLER_ARG"); s != "" {
		if r, err := strconv.ParseFloat(s, 64); err == nil && r >= 0 && r <= 1 {
			return sdktrace.TraceIDRatioBased(r)
		}
	}
	return sdktrace.AlwaysSample()
}
