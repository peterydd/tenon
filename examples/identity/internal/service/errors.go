package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/peterydd/tenon/apperr"
)

const (
	codeInvalidCredentials = "invalid_credentials"
	codeUnauthenticated    = "unauthenticated"
	codeRateLimited        = "rate_limited"
	codeValidation         = "validation_error"
	codeInternal           = "internal_error"
	codeUnavailable        = "service_unavailable"
)

type publicError = apperr.Error

// RateLimitedError is returned when a login attempt is denied. RetryAfter is
// the duration callers may use for a Retry-After response header.
type RateLimitedError struct {
	*publicError
	// RetryAfter is the limiter-provided delay for a Retry-After response.
	RetryAfter time.Duration
}

// Error returns the stable public error representation.
func (e *RateLimitedError) Error() string { return e.publicError.Error() }

// Unwrap exposes the application error for errors.As and errors.Is.
func (e *RateLimitedError) Unwrap() error { return e.publicError }

// RetryAfterDuration returns the limiter-provided retry delay.
func (e *RateLimitedError) RetryAfterDuration() time.Duration { return e.RetryAfter }

type opaqueCause struct{ cause error }

func (e opaqueCause) Error() string { return "authentication operation failed" }
func (e opaqueCause) Unwrap() error { return e.cause }

func safeWrap(cause error, code string, status int, title, detail string) error {
	wrapped := error(cause)
	if cause != nil {
		wrapped = opaqueCause{cause: cause}
	}
	app, err := apperr.Wrap(wrapped, code, status, title, detail)
	if err != nil {
		return fmt.Errorf("build application error: %w", err)
	}
	return app
}

func validationError(detail string) error {
	return safeWrap(nil, codeValidation, 400, "Validation error", detail)
}

func invalidCredentialsError() error {
	return safeWrap(nil, codeInvalidCredentials, 401, "Invalid credentials", "The credentials are invalid.")
}

func invalidCredentialsCauseError(cause error) error {
	return safeWrap(cause, codeInvalidCredentials, 401, "Invalid credentials", "The credentials are invalid.")
}

func unauthenticatedError() error {
	return safeWrap(nil, codeUnauthenticated, 401, "Unauthenticated", "Authentication is required.")
}

func unavailableError(cause error) error {
	return safeWrap(cause, codeUnavailable, 503, "Service unavailable", "The authentication service is temporarily unavailable.")
}

func internalError(cause error) error {
	return safeWrap(cause, codeInternal, 500, "Internal error", "The authentication request could not be completed.")
}

func rateLimitedError(delay time.Duration) error {
	app := safeWrap(nil, codeRateLimited, 429, "Too many attempts", "Too many authentication attempts.")
	public, ok := app.(*apperr.Error)
	if !ok {
		return app
	}
	return &RateLimitedError{publicError: public, RetryAfter: delay}
}

func isContextError(err error) bool {
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}
