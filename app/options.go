package app

import (
	"fmt"
	"time"
)

const defaultShutdownTimeout = 10 * time.Second

type Option func(*App) error

func WithShutdownTimeout(timeout time.Duration) Option {
	return func(a *App) error {
		if timeout <= 0 {
			return fmt.Errorf("shutdown timeout must be positive: %s", timeout)
		}
		a.shutdownTimeout = timeout
		return nil
	}
}
