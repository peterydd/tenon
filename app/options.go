package app

import (
	"fmt"
	"time"
)

const defaultShutdownTimeout = 10 * time.Second

// Option validates and applies application construction settings.
type Option func(*App) error

// WithShutdownTimeout limits the time allowed for each component to stop.
func WithShutdownTimeout(timeout time.Duration) Option {
	return func(a *App) error {
		if timeout <= 0 {
			return fmt.Errorf("shutdown timeout must be positive: %s", timeout)
		}
		a.shutdownTimeout = timeout
		return nil
	}
}
