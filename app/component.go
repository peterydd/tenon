// Package app coordinates explicit component startup, runtime monitoring, and shutdown.
package app

import (
	"context"
	"errors"
)

// ErrRunnerExited reports that a runner returned without an error before its context was canceled.
var ErrRunnerExited = errors.New("component runner exited without error")

// Component participates in application startup and shutdown.
type Component interface {
	Name() string
	Start(context.Context) error
	Stop(context.Context) error
}

// Runner performs a component's blocking runtime work.
type Runner interface {
	Run(context.Context) error
}
