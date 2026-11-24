package token

import (
	"errors"
	"time"
)

// Option configures a Manager.
type Option func(*options) error

type options struct{ clock func() time.Time }

// WithClock supplies a clock for signing and validation.
func WithClock(clock func() time.Time) Option {
	return func(o *options) error {
		if clock == nil {
			return errors.New("nil token clock")
		}
		o.clock = clock
		return nil
	}
}
