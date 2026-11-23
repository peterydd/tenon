package otel

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

type countingExporter struct {
	sdktrace.SpanExporter
	shutdownCalls atomic.Int32
}

func (e *countingExporter) Shutdown(ctx context.Context) error {
	e.shutdownCalls.Add(1)
	return e.SpanExporter.Shutdown(ctx)
}

func TestProviderExportsSpansWithResourceAndW3CPropagation(t *testing.T) {
	memoryExporter := tracetest.NewInMemoryExporter()
	exporter := &countingExporter{SpanExporter: memoryExporter}
	provider, err := NewWithExporter(Config{
		ServiceName:    "tenon-test",
		ServiceVersion: "v0.1.0",
		Environment:    "test",
	}, exporter)
	if err != nil {
		t.Fatal(err)
	}
	ctx, span := provider.TracerProvider().Tracer("test").Start(context.Background(), "operation")
	carrier := propagation.HeaderCarrier(http.Header{})
	provider.Propagator().Inject(ctx, carrier)
	span.End()
	if err := provider.sdk.ForceFlush(context.Background()); err != nil {
		t.Fatal(err)
	}
	if carrier.Get("traceparent") == "" {
		t.Fatal("traceparent was not injected")
	}
	spans := memoryExporter.GetSpans()
	if len(spans) != 1 {
		t.Fatalf("exported spans = %d", len(spans))
	}
	attributes := map[string]string{}
	for _, item := range spans[0].Resource.Attributes() {
		if item.Value.Type() == attribute.STRING {
			attributes[string(item.Key)] = item.Value.AsString()
		}
	}
	for key, want := range map[string]string{
		"service.name":                "tenon-test",
		"service.version":             "v0.1.0",
		"deployment.environment.name": "test",
	} {
		if attributes[key] != want {
			t.Fatalf("resource %s = %q, want %q", key, attributes[key], want)
		}
	}
	if err := provider.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := provider.Stop(context.Background()); err != nil {
		t.Fatalf("second Stop() error = %v", err)
	}
	if calls := exporter.shutdownCalls.Load(); calls != 1 {
		t.Fatalf("exporter Shutdown() calls = %d, want 1", calls)
	}
}

func TestProviderRequiredAndDegradedExporterFailure(t *testing.T) {
	factoryErr := errors.New("collector unavailable")
	factory := func(context.Context, Config) (sdktrace.SpanExporter, error) {
		return nil, factoryErr
	}
	if _, err := newWithFactory(context.Background(), Config{ServiceName: "required", Required: true}, slog.Default(), factory); !errors.Is(err, factoryErr) {
		t.Fatalf("required error = %v", err)
	}
	var output bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&output, nil))
	provider, err := newWithFactory(context.Background(), Config{ServiceName: "degraded"}, logger, factory)
	if err != nil {
		t.Fatal(err)
	}
	if provider.sdk != nil {
		t.Fatal("degraded provider unexpectedly contains an SDK provider")
	}
	if !strings.Contains(output.String(), "collector unavailable") {
		t.Fatalf("degraded log = %s", output.String())
	}
	if err := provider.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestProviderDisabledDoesNotInitializeExporter(t *testing.T) {
	called := false
	factory := func(context.Context, Config) (sdktrace.SpanExporter, error) {
		called = true
		return nil, errors.New("must not be called")
	}
	provider, err := newWithFactory(
		context.Background(),
		Config{ServiceName: "disabled", Disabled: true},
		slog.Default(),
		factory,
	)
	if err != nil {
		t.Fatal(err)
	}
	if called || provider.sdk != nil {
		t.Fatalf("called=%v sdk=%v", called, provider.sdk)
	}
}
