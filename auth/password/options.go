package password

import "io"

type options struct{ random io.Reader }

// Option customizes a Hasher during construction.
type Option func(*options) error

// WithRandom injects the entropy source used to generate salts.
func WithRandom(r io.Reader) Option {
	return func(o *options) error {
		if r == nil {
			return errInvalidRandom
		}
		o.random = r
		return nil
	}
}
