package limit

import (
	"errors"
	"time"
)

const (
	defaultWindow           = 15 * time.Minute
	defaultCombinationLimit = 5
	defaultSourceLimit      = 50
	defaultMaxEntries       = 10000
)

// Config controls the fixed-window login limiter.
type Config struct {
	// Window is the duration of each fixed counting window.
	Window time.Duration
	// CombinationLimit is the maximum attempts for one email and source pair.
	CombinationLimit int
	// SourceLimit is the maximum attempts for one source across email addresses.
	SourceLimit int
	// MaxEntries bounds the number of stored hashed buckets.
	MaxEntries int
}

func (c *Config) normalize() error {
	if c.Window == 0 {
		c.Window = defaultWindow
	}
	if c.CombinationLimit == 0 {
		c.CombinationLimit = defaultCombinationLimit
	}
	if c.SourceLimit == 0 {
		c.SourceLimit = defaultSourceLimit
	}
	if c.MaxEntries == 0 {
		c.MaxEntries = defaultMaxEntries
	}
	if c.Window <= 0 || c.CombinationLimit <= 0 || c.SourceLimit <= 0 || c.MaxEntries <= 0 {
		return errors.New("limit: invalid configuration")
	}
	return nil
}

// Option customizes a Memory limiter.
type Option func(*Memory)

// WithClock injects the clock used by a Memory limiter.
func WithClock(now func() time.Time) Option {
	return func(m *Memory) {
		if now != nil {
			m.now = now
		}
	}
}
