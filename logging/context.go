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

func WithRequestID(ctx context.Context, value string) context.Context {
	return context.WithValue(ctx, requestIDKey, value)
}

func WithTraceID(ctx context.Context, value string) context.Context {
	return context.WithValue(ctx, traceIDKey, value)
}

func WithUserID(ctx context.Context, value string) context.Context {
	return context.WithValue(ctx, userIDKey, value)
}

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
