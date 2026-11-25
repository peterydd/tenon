package service

import (
	"errors"
	"log/slog"
	"reflect"
	"time"

	"go.opentelemetry.io/otel/trace"
	"go.opentelemetry.io/otel/trace/noop"
)

// AuthConfig controls authentication service policy.
type AuthConfig struct {
	// FamilyTTL is the absolute lifetime of a refresh-token family. Zero uses 30 days.
	FamilyTTL time.Duration
}

type authOptions struct {
	logger         *slog.Logger
	tracerProvider trace.TracerProvider
	clock          func() time.Time
	idGenerator    func() (string, error)
}

// AuthOption customizes an AuthService during construction.
type AuthOption func(*authOptions) error

// WithAuthLogger supplies the structured audit logger.
func WithAuthLogger(logger *slog.Logger) AuthOption {
	return func(options *authOptions) error {
		if logger == nil {
			return errors.New("nil auth logger")
		}
		options.logger = logger
		return nil
	}
}

// WithAuthTracerProvider supplies the OpenTelemetry tracer provider.
func WithAuthTracerProvider(provider trace.TracerProvider) AuthOption {
	return func(options *authOptions) error {
		if nilDependency(provider) {
			return errors.New("nil auth tracer provider")
		}
		options.tracerProvider = provider
		return nil
	}
}

// WithAuthClock supplies the clock used for all authentication state transitions.
func WithAuthClock(clock func() time.Time) AuthOption {
	return func(options *authOptions) error {
		if clock == nil {
			return errors.New("nil auth clock")
		}
		options.clock = clock
		return nil
	}
}

// WithAuthIDGenerator supplies the application UUID generator.
func WithAuthIDGenerator(generator func() (string, error)) AuthOption {
	return func(options *authOptions) error {
		if generator == nil {
			return errors.New("nil auth id generator")
		}
		options.idGenerator = generator
		return nil
	}
}

func defaultAuthOptions() authOptions {
	return authOptions{
		logger:         slog.Default(),
		tracerProvider: noop.NewTracerProvider(),
		clock:          time.Now,
		idGenerator:    newUUIDv7,
	}
}

func nilDependency(value any) bool {
	if value == nil {
		return true
	}
	reflected := reflect.ValueOf(value)
	switch reflected.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return reflected.IsNil()
	default:
		return false
	}
}
