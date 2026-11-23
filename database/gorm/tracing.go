package gormdb

import (
	"context"
	"strings"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

// These wrappers apply only to the tracer supplied to GORM's plugin. Native
// driver errors can contain query data even when query variables are excluded.
type safeTracerProvider struct{ trace.TracerProvider }
type safeTracer struct{ trace.Tracer }
type safeSpan struct{ trace.Span }

func (p safeTracerProvider) Tracer(name string, opts ...trace.TracerOption) trace.Tracer {
	return safeTracer{p.TracerProvider.Tracer(name, opts...)}
}

func (t safeTracer) Start(ctx context.Context, name string, opts ...trace.SpanStartOption) (context.Context, trace.Span) {
	ctx, span := t.Tracer.Start(ctx, name, opts...)
	wrapped := safeSpan{span}
	return trace.ContextWithSpan(ctx, wrapped), wrapped
}

func (s safeSpan) RecordError(err error, _ ...trace.EventOption) {
	if err != nil {
		s.Span.SetAttributes(attribute.String("error.type", string(Classify(err))))
	}
}

func (s safeSpan) SetStatus(code codes.Code, _ string) {
	s.Span.SetStatus(code, "")
}

// queryOperation reduces SQL to a fixed vocabulary. It never returns query text,
// identifiers, literals, variables, or comments, including for malformed input.
func queryOperation(query string) string {
	for {
		query = strings.TrimSpace(query)
		switch {
		case strings.HasPrefix(query, "/*"):
			end := strings.Index(query[2:], "*/")
			if end < 0 {
				return "OTHER"
			}
			query = query[end+4:]
		case strings.HasPrefix(query, "--"), strings.HasPrefix(query, "#"):
			end := strings.IndexAny(query, "\r\n")
			if end < 0 {
				return "OTHER"
			}
			query = query[end+1:]
		default:
			end := 0
			for end < len(query) {
				c := query[end]
				if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_') {
					break
				}
				end++
			}
			switch operation := strings.ToUpper(query[:end]); operation {
			case "SELECT", "INSERT", "UPDATE", "DELETE", "CREATE", "ALTER", "DROP", "PRAGMA":
				return operation
			default:
				return "OTHER"
			}
		}
	}
}
