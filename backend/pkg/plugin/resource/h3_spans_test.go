package resource

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

func recordResourceSpans(t *testing.T) *tracetest.InMemoryExporter {
	t.Helper()
	exporter := tracetest.NewInMemoryExporter()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter))
	previous := tracer
	tracer = provider.Tracer("test")
	t.Cleanup(func() {
		tracer = previous
		_ = provider.Shutdown(context.Background())
	})
	return exporter
}

func TestConnectionWorkloadSpans(t *testing.T) {
	h := newHealthHarness(t)
	exporter := recordResourceSpans(t)
	h.timers.fire(t)
	if _, err := h.ctrl.CheckConnection(testInvocationContext(), failurePlugin, "c1"); err != nil {
		t.Fatal(err)
	}
	if _, err := h.ctrl.GetAllConnectionStates(testInvocationContext()); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"resource.health_probe":           "periodic",
		"resource.CheckConnection":        "interactive",
		"resource.GetAllConnectionStates": "inventory",
	}
	for _, span := range exporter.GetSpans() {
		for _, attr := range span.Attributes {
			if attr.Key == "omniview.probe.workload" {
				if value, ok := want[span.Name]; !ok || value != attr.Value.AsString() {
					t.Fatalf("unexpected workload on %s: %v", span.Name, attr.Value)
				}
				delete(want, span.Name)
			}
		}
	}
	if len(want) != 0 {
		t.Fatalf("missing workload labels: %v", want)
	}
}

func TestH3OperationSpanClassifiesAndRedacts(t *testing.T) {
	exporter := recordResourceSpans(t)
	_, end := h3StartOperation(context.Background(), "resource.test")
	err := errors.New("fake-provider-token-abc123")
	end(&err)
	spans := exporter.GetSpans()
	if len(spans) != 1 || spans[0].Name != "resource.test" {
		t.Fatalf("unexpected spans: %v", spans)
	}
	attrs := map[string]string{}
	for _, attr := range spans[0].Attributes {
		attrs[string(attr.Key)] = attr.Value.AsString()
	}
	if attrs["omniview.outcome"] != "error" || attrs["error.type"] != "unknown" {
		t.Fatalf("unexpected classification: %v", attrs)
	}
	if strings.Contains(fmt.Sprint(spans[0].Attributes, spans[0].Events, spans[0].Status), "fake-provider-token-abc123") {
		t.Fatal("provider error text leaked")
	}
	exporter.Reset()
	wrapper := &ServiceWrapper{}
	_, err = wrapper.NativeQuery(context.Background(), "plugin", `{"token":"fake-secret",`)
	if err == nil {
		t.Fatal("expected invalid transport input to fail")
	}
	spans = exporter.GetSpans()
	if len(spans) != 1 || spans[0].Name != "resource.NativeQuery" {
		t.Fatalf("unexpected spans: %v", spans)
	}
	if strings.Contains(fmt.Sprint(spans[0].Attributes, spans[0].Events, spans[0].Status), "fake-secret") {
		t.Fatal("transport input leaked")
	}
}
