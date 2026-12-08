package platform

import (
	"testing"

	"go.opentelemetry.io/otel"
)

func TestInitTracingWithoutCollector(t *testing.T) {
	previousProvider := otel.GetTracerProvider()
	previousPropagator := otel.GetTextMapPropagator()
	t.Cleanup(func() {
		otel.SetTracerProvider(previousProvider)
		otel.SetTextMapPropagator(previousPropagator)
	})

	_, shutdown, err := InitTracing(t.Context(), Config{
		ServiceName:  "smoke-test",
		OTLPEndpoint: "http://127.0.0.1:1",
	})
	if err != nil {
		t.Fatalf("initialize tracing without a collector: %v", err)
	}
	if err := shutdown(t.Context()); err != nil {
		t.Fatalf("shut down tracing: %v", err)
	}
}
