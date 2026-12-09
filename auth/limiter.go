package auth

import (
	"context"
	"time"
)

// LoginAttempt identifies the bucket consumed by a login attempt.
type LoginAttempt struct {
	// Email identifies the account being authenticated.
	Email string
	// Source identifies the origin bucket for the attempt.
	Source string
}

// AttemptLimiter bounds pending login attempts and counts failures.
type AttemptLimiter interface {
	Allow(context.Context, LoginAttempt) (time.Duration, error)
	Success(context.Context, LoginAttempt) error
}
