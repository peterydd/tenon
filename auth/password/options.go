package password

import "io"

type options struct{ random io.Reader }

type Option func(*options) error

func WithRandom(r io.Reader) Option {
	return func(o *options) error {
		if r == nil {
			return errInvalidRandom
		}
		o.random = r
		return nil
	}
}
