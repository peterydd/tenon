package gormdb

import (
	"fmt"
	"log/slog"
	"reflect"

	"go.opentelemetry.io/otel/trace"
)

// Option configures database construction.
type Option func(*options) error

type options struct {
	logger         *slog.Logger
	tracerProvider trace.TracerProvider
	slowQueryLog   bool
}

// WithLogger sets the logger for safe slow-query records. A nil logger is invalid.
// The default logger is slog.Default() at construction time.
func WithLogger(logger *slog.Logger) Option {
	return func(opts *options) error {
		if logger == nil {
			return fmt.Errorf("database logger is required")
		}
		opts.logger = logger
		return nil
	}
}

// WithTracerProvider enables sanitized database spans on the supplied provider.
// A nil provider is invalid; the caller owns the provider's lifecycle.
func WithTracerProvider(provider trace.TracerProvider) Option {
	return func(opts *options) error {
		if provider == nil || (reflect.ValueOf(provider).Kind() == reflect.Pointer && reflect.ValueOf(provider).IsNil()) {
			return fmt.Errorf("database tracer provider is required")
		}
		opts.tracerProvider = provider
		return nil
	}
}

// WithoutSlowQueryLog disables the slow-query callback plugin.
func WithoutSlowQueryLog() Option {
	return func(opts *options) error {
		opts.slowQueryLog = false
		return nil
	}
}
