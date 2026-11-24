package gintransport

import (
	"context"

	"go.opentelemetry.io/contrib/instrumentation/github.com/gin-gonic/gin/otelgin"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
	"go.opentelemetry.io/otel/trace/noop"

	"github.com/gin-gonic/gin"

	"github.com/peterydd/tenon/logging"
)

// Tracing instruments Gin requests using explicit tracing dependencies.
// HTTP span status descriptions are omitted because Gin errors can retain
// sensitive native causes. Status codes and error-type attributes are preserved.
func Tracing(serviceName string, provider trace.TracerProvider, propagator propagation.TextMapPropagator) gin.HandlerFunc {
	if provider == nil {
		provider = noop.NewTracerProvider()
	}
	if propagator == nil {
		propagator = propagation.NewCompositeTextMapPropagator(propagation.TraceContext{}, propagation.Baggage{})
	}
	return otelgin.Middleware(
		serviceName,
		otelgin.WithTracerProvider(statusRedactingProvider{TracerProvider: provider}),
		otelgin.WithPropagators(propagator),
	)
}

// Redact at the instrumentation boundary: otelgin renders c.Errors into status
// descriptions after handlers return. Keep those original errors available to
// Gin middleware and avoid changing the caller's provider or child spans.
type statusRedactingProvider struct{ trace.TracerProvider }

func (p statusRedactingProvider) Tracer(name string, options ...trace.TracerOption) trace.Tracer {
	return statusRedactingTracer{Tracer: p.TracerProvider.Tracer(name, options...)}
}

type statusRedactingTracer struct{ trace.Tracer }

func (t statusRedactingTracer) Start(ctx context.Context, name string, options ...trace.SpanStartOption) (context.Context, trace.Span) {
	ctx, span := t.Tracer.Start(ctx, name, options...)
	// The request keeps its original span context; only the span handle used by
	// otelgin is wrapped, so application instrumentation retains normal behavior.
	return ctx, statusRedactingSpan{Span: span}
}

type statusRedactingSpan struct{ trace.Span }

func (s statusRedactingSpan) SetStatus(code codes.Code, _ string) {
	s.Span.SetStatus(code, "")
}

// TraceContext adds the active trace identifier to Tenon's logging context.
func TraceContext() gin.HandlerFunc {
	return func(c *gin.Context) {
		spanContext := trace.SpanContextFromContext(c.Request.Context())
		if spanContext.IsValid() {
			ctx := logging.WithTraceID(c.Request.Context(), spanContext.TraceID().String())
			c.Request = c.Request.WithContext(ctx)
		}
		c.Next()
	}
}
