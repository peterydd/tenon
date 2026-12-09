package limit

import (
	"context"
	"crypto/sha256"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/peterydd/tenon/auth"
)

var errInvalidAttempt = errors.New("limit: invalid login attempt")

const (
	maxEmailLength  = 320
	maxSourceLength = 256
)

type bucket struct {
	count     int
	expiresAt time.Time
}

// Memory is a bounded, single-process fixed-window login attempt limiter.
type Memory struct {
	mu      sync.Mutex
	config  Config
	now     func() time.Time
	buckets map[[sha256.Size]byte]bucket
}

// NewMemory constructs a bounded in-memory login limiter.
func NewMemory(config Config, options ...Option) (*Memory, error) {
	if err := config.normalize(); err != nil {
		return nil, err
	}
	m := &Memory{config: config, now: time.Now, buckets: make(map[[sha256.Size]byte]bucket)}
	for _, option := range options {
		if option != nil {
			option(m)
		}
	}
	return m, nil
}

// Allow reserves one login attempt against both failure buckets, returning the remaining block time.
func (m *Memory) Allow(ctx context.Context, attempt auth.LoginAttempt) (time.Duration, error) {
	if err := validateContextAttempt(ctx, attempt); err != nil {
		return 0, err
	}
	combinationKey := hashKey("combination", attempt.Email, attempt.Source)
	sourceKey := hashKey("source", attempt.Source, "")
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	now := m.now()
	m.expire(now)
	combination, combinationExists := m.buckets[combinationKey]
	source, sourceExists := m.buckets[sourceKey]
	if combinationExists && combination.count >= m.config.CombinationLimit {
		return remaining(combination.expiresAt, now), nil
	}
	if sourceExists && source.count >= m.config.SourceLimit {
		return remaining(source.expiresAt, now), nil
	}
	missing := 0
	if !combinationExists {
		missing++
	}
	if !sourceExists {
		missing++
	}
	if len(m.buckets)+missing > m.config.MaxEntries {
		return m.config.Window, nil
	}
	expiresAt := now.Add(m.config.Window)
	if !combinationExists {
		combination = bucket{expiresAt: expiresAt}
	}
	if !sourceExists {
		source = bucket{expiresAt: expiresAt}
	}
	combination.count++
	source.count++
	m.buckets[combinationKey] = combination
	m.buckets[sourceKey] = source
	return 0, nil
}

// Success releases a successful attempt's source reservation and clears its combination bucket.
func (m *Memory) Success(ctx context.Context, attempt auth.LoginAttempt) error {
	if err := validateContextAttempt(ctx, attempt); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	m.mu.Lock()
	now := m.now()
	m.expire(now)
	delete(m.buckets, hashKey("combination", attempt.Email, attempt.Source))
	sourceKey := hashKey("source", attempt.Source, "")
	if source, ok := m.buckets[sourceKey]; ok && source.count > 0 {
		source.count--
		if source.count == 0 {
			delete(m.buckets, sourceKey)
		} else {
			m.buckets[sourceKey] = source
		}
	}
	m.mu.Unlock()
	return nil
}

func validateContextAttempt(ctx context.Context, attempt auth.LoginAttempt) error {
	if ctx == nil {
		return errors.New("limit: nil context")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if invalidText(attempt.Email, maxEmailLength) || invalidText(attempt.Source, maxSourceLength) {
		return errInvalidAttempt
	}
	return nil
}

func invalidText(value string, maxLength int) bool {
	if len(value) == 0 || len(value) > maxLength || strings.TrimSpace(value) == "" {
		return true
	}
	for i := 0; i < len(value); i++ {
		if value[i] < 0x20 || value[i] == 0x7f {
			return true
		}
	}
	return false
}

func hashKey(domain, first, second string) [sha256.Size]byte {
	h := sha256.New()
	h.Write([]byte(domain))
	h.Write([]byte{0})
	h.Write([]byte(first))
	if second != "" {
		h.Write([]byte{0})
		h.Write([]byte(second))
	}
	var key [sha256.Size]byte
	copy(key[:], h.Sum(nil))
	return key
}

func (m *Memory) expire(now time.Time) {
	for key, value := range m.buckets {
		if !value.expiresAt.After(now) {
			delete(m.buckets, key)
		}
	}
}

func remaining(expiresAt, now time.Time) time.Duration {
	if d := expiresAt.Sub(now); d > 0 {
		return d
	}
	return time.Nanosecond
}

var _ auth.AttemptLimiter = (*Memory)(nil)
