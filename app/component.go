package app

import (
	"context"
	"errors"
)

var ErrRunnerExited = errors.New("component runner exited without error")

type Component interface {
	Name() string
	Start(context.Context) error
	Stop(context.Context) error
}

type Runner interface {
	Run(context.Context) error
}
