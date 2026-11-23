// Package logging constructs contextual structured loggers with secret redaction.
package logging

import (
	"context"
	"log/slog"
)

type contextKey uint8

const (
	requestIDKey contextKey = iota
	traceIDKey
	userIDKey
)

// WithRequestID returns a context carrying a request correlation identifier.
func WithRequestID(ctx context.Context, value string) context.Context {
	return context.WithValue(ctx, requestIDKey, value)
}

// WithTraceID returns a context carrying a distributed trace identifier.
func WithTraceID(ctx context.Context, value string) context.Context {
	return context.WithValue(ctx, traceIDKey, value)
}

// WithUserID returns a context carrying an authenticated user identifier.
func WithUserID(ctx context.Context, value string) context.Context {
	return context.WithValue(ctx, userIDKey, value)
}

// FromContext enriches base with the correlation identifiers present in ctx.
func FromContext(ctx context.Context, base *slog.Logger) *slog.Logger {
	if base == nil {
		base = slog.Default()
	}
	attributes := make([]any, 0, 6)
	for _, item := range []struct {
		key   contextKey
		label string
	}{
		{requestIDKey, "request_id"},
		{traceIDKey, "trace_id"},
		{userIDKey, "user_id"},
	} {
		if value, ok := ctx.Value(item.key).(string); ok && value != "" {
			attributes = append(attributes, item.label, value)
		}
	}
	return base.With(attributes...)
}
