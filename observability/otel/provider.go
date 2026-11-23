// Package otel provides explicit OpenTelemetry provider lifecycle management.
package otel

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"go.opentelemetry.io/otel/trace"
	"go.opentelemetry.io/otel/trace/noop"

	"github.com/peterydd/tenon/app"
)

// Config controls OpenTelemetry resource identity and OTLP export behavior.
type Config struct {
	ServiceName    string
	ServiceVersion string
	Environment    string
	Endpoint       string
	Insecure       bool
	Required       bool
	Disabled       bool
}

type exporterFactory func(context.Context, Config) (sdktrace.SpanExporter, error)

// Provider owns an explicit tracer provider and W3C propagator.
type Provider struct {
	tracerProvider trace.TracerProvider
	sdk            *sdktrace.TracerProvider
	propagator     propagation.TextMapPropagator
	stopOnce       sync.Once
	stopErr        error
}

// New creates an OTLP-backed provider, or a no-op provider when export is optional and initialization fails.
func New(ctx context.Context, cfg Config, logger *slog.Logger) (*Provider, error) {
	return newWithFactory(ctx, cfg, logger, newOTLPExporter)
}

// NewWithExporter creates a synchronously exporting provider for tests and local integrations.
func NewWithExporter(cfg Config, exporter sdktrace.SpanExporter) (*Provider, error) {
	if exporter == nil {
		return nil, errors.New("span exporter must not be nil")
	}
	return buildProvider(context.Background(), cfg, exporter, true)
}

func newWithFactory(ctx context.Context, cfg Config, logger *slog.Logger, factory exporterFactory) (*Provider, error) {
	if err := validateConfig(cfg); err != nil {
		return nil, err
	}
	if logger == nil {
		logger = slog.Default()
	}
	if cfg.Disabled {
		return newNoopProvider(), nil
	}
	exporter, err := factory(ctx, cfg)
	if err != nil {
		if cfg.Required {
			return nil, fmt.Errorf("initialize OTLP exporter: %w", err)
		}
		logger.Error("OpenTelemetry exporter unavailable; tracing disabled", slog.Any("error", err))
		return newNoopProvider(), nil
	}
	return buildProvider(ctx, cfg, exporter, false)
}

func newOTLPExporter(ctx context.Context, cfg Config) (sdktrace.SpanExporter, error) {
	options := make([]otlptracegrpc.Option, 0, 2)
	if cfg.Endpoint != "" {
		options = append(options, otlptracegrpc.WithEndpoint(cfg.Endpoint))
	}
	if cfg.Insecure {
		options = append(options, otlptracegrpc.WithInsecure())
	}
	return otlptracegrpc.New(ctx, options...)
}

func buildProvider(ctx context.Context, cfg Config, exporter sdktrace.SpanExporter, synchronous bool) (*Provider, error) {
	if err := validateConfig(cfg); err != nil {
		return nil, err
	}
	attributes := []attribute.KeyValue{semconv.ServiceName(cfg.ServiceName)}
	if cfg.ServiceVersion != "" {
		attributes = append(attributes, semconv.ServiceVersion(cfg.ServiceVersion))
	}
	if cfg.Environment != "" {
		attributes = append(attributes, attribute.String("deployment.environment.name", cfg.Environment))
	}
	res, err := resource.New(ctx, resource.WithAttributes(attributes...))
	if err != nil {
		return nil, fmt.Errorf("create OpenTelemetry resource: %w", err)
	}
	options := []sdktrace.TracerProviderOption{
		sdktrace.WithResource(res),
		sdktrace.WithSampler(sdktrace.ParentBased(sdktrace.AlwaysSample())),
	}
	if synchronous {
		options = append(options, sdktrace.WithSyncer(exporter))
	} else {
		options = append(options, sdktrace.WithBatcher(exporter))
	}
	sdk := sdktrace.NewTracerProvider(options...)
	return &Provider{
		tracerProvider: sdk,
		sdk:            sdk,
		propagator: propagation.NewCompositeTextMapPropagator(
			propagation.TraceContext{},
			propagation.Baggage{},
		),
	}, nil
}

func newNoopProvider() *Provider {
	return &Provider{
		tracerProvider: noop.NewTracerProvider(),
		propagator: propagation.NewCompositeTextMapPropagator(
			propagation.TraceContext{},
			propagation.Baggage{},
		),
	}
}

func validateConfig(cfg Config) error {
	if strings.TrimSpace(cfg.ServiceName) == "" {
		return errors.New("OpenTelemetry service name must not be empty")
	}
	return nil
}

// Name identifies this lifecycle component.
func (p *Provider) Name() string { return "opentelemetry" }

// Start validates the application context; initialization occurs in the constructor.
func (p *Provider) Start(ctx context.Context) error { return ctx.Err() }

// Stop flushes and shuts down the SDK provider once.
func (p *Provider) Stop(ctx context.Context) error {
	p.stopOnce.Do(func() {
		if p.sdk != nil {
			p.stopErr = p.sdk.Shutdown(ctx)
		}
	})
	return p.stopErr
}

// TracerProvider returns the explicit provider used by instrumentation.
func (p *Provider) TracerProvider() trace.TracerProvider { return p.tracerProvider }

// Propagator returns the explicit W3C Trace Context and Baggage propagator.
func (p *Provider) Propagator() propagation.TextMapPropagator { return p.propagator }

var _ app.Component = (*Provider)(nil)
