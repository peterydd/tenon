package gintransport

import (
	"go.opentelemetry.io/contrib/instrumentation/github.com/gin-gonic/gin/otelgin"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
	"go.opentelemetry.io/otel/trace/noop"

	"github.com/gin-gonic/gin"

	"github.com/peterydd/tenon/logging"
)

// Tracing instruments Gin requests using explicit tracing dependencies.
func Tracing(serviceName string, provider trace.TracerProvider, propagator propagation.TextMapPropagator) gin.HandlerFunc {
	if provider == nil {
		provider = noop.NewTracerProvider()
	}
	if propagator == nil {
		propagator = propagation.NewCompositeTextMapPropagator(propagation.TraceContext{}, propagation.Baggage{})
	}
	return otelgin.Middleware(
		serviceName,
		otelgin.WithTracerProvider(provider),
		otelgin.WithPropagators(propagator),
	)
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
