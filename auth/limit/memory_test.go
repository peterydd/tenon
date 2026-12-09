package limit

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/peterydd/tenon/auth"
)

type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *fakeClock) Now() time.Time          { c.mu.Lock(); defer c.mu.Unlock(); return c.now }
func (c *fakeClock) Advance(d time.Duration) { c.mu.Lock(); c.now = c.now.Add(d); c.mu.Unlock() }

func testMemory(t *testing.T, cfg Config, clock *fakeClock) *Memory {
	t.Helper()
	m, err := NewMemory(cfg, WithClock(clock.Now))
	if err != nil {
		t.Fatalf("NewMemory: %v", err)
	}
	return m
}

func TestMemoryCombinationAndSourceLimits(t *testing.T) {
	clock := &fakeClock{now: time.Unix(100, 0)}
	m := testMemory(t, Config{Window: time.Minute, CombinationLimit: 5, SourceLimit: 50, MaxEntries: 1000}, clock)
	ctx := context.Background()
	attempt := auth.LoginAttempt{Email: "a@example.com", Source: "ip-1"}
	for i := 0; i < 5; i++ {
		if retry, err := m.Allow(ctx, attempt); err != nil || retry != 0 {
			t.Fatalf("attempt %d: retry=%v err=%v", i+1, retry, err)
		}
	}
	blockedRetry, err := m.Allow(ctx, attempt)
	if err != nil || blockedRetry <= 0 {
		t.Fatalf("blocked retry=%v err=%v", blockedRetry, err)
	}
	sourceMemory := testMemory(t, Config{Window: time.Minute, CombinationLimit: 100, SourceLimit: 50, MaxEntries: 1000}, clock)
	for i := 0; i < 50; i++ {
		retry, err := sourceMemory.Allow(ctx, auth.LoginAttempt{Email: fmt.Sprintf("other%d@example.com", i), Source: "ip-1"})
		if err != nil || retry != 0 {
			t.Fatalf("distinct email %d should be allowed: retry=%v err=%v", i, retry, err)
		}
	}
	retry, err := sourceMemory.Allow(ctx, auth.LoginAttempt{Email: "last@example.com", Source: "ip-1"})
	if err != nil || retry <= 0 {
		t.Fatalf("51st source attempt should block: retry=%v err=%v", retry, err)
	}
	if retry2, err := sourceMemory.Allow(ctx, auth.LoginAttempt{Email: "last@example.com", Source: "ip-1"}); err != nil || retry2 <= 0 {
		t.Fatalf("blocked source attempt must not increment: retry=%v err=%v", retry2, err)
	}
}

func TestMemorySuccessClearsCombinationAndSourceCountsFailures(t *testing.T) {
	clock := &fakeClock{now: time.Unix(100, 0)}
	m := testMemory(t, Config{Window: time.Minute, CombinationLimit: 1, SourceLimit: 2, MaxEntries: 100}, clock)
	ctx := context.Background()
	a := auth.LoginAttempt{Email: "a@example.com", Source: "ip"}
	b := auth.LoginAttempt{Email: "b@example.com", Source: "ip"}
	if _, err := m.Allow(ctx, a); err != nil {
		t.Fatal(err)
	}
	if err := m.Success(ctx, a); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Allow(ctx, a); err != nil {
		t.Fatal(err)
	}
	if retry, err := m.Allow(ctx, b); err != nil || retry != 0 {
		t.Fatalf("second source failure should be allowed retry=%v err=%v", retry, err)
	}
	if retry, err := m.Allow(ctx, auth.LoginAttempt{Email: "c@example.com", Source: "ip"}); err != nil || retry <= 0 {
		t.Fatalf("third source failure should be blocked retry=%v err=%v", retry, err)
	}
	clock.Advance(time.Minute)
	if retry, err := m.Allow(ctx, b); err != nil || retry != 0 {
		t.Fatalf("expiry should restore retry=%v err=%v", retry, err)
	}
}

func TestMemorySuccessfulLoginDoesNotConsumeSourceFailureLimit(t *testing.T) {
	clock := &fakeClock{now: time.Unix(100, 0)}
	m := testMemory(t, Config{Window: time.Minute, CombinationLimit: 5, SourceLimit: 1, MaxEntries: 100}, clock)
	ctx := context.Background()
	first := auth.LoginAttempt{Email: "first@example.com", Source: "shared-source"}
	if retry, err := m.Allow(ctx, first); err != nil || retry != 0 {
		t.Fatalf("first login admission: retry=%v err=%v", retry, err)
	}
	if err := m.Success(ctx, first); err != nil {
		t.Fatal(err)
	}
	second := auth.LoginAttempt{Email: "second@example.com", Source: "shared-source"}
	if retry, err := m.Allow(ctx, second); err != nil || retry != 0 {
		t.Fatalf("successful login consumed source failure limit: retry=%v err=%v", retry, err)
	}
}

func TestMemoryValidationAndCancellation(t *testing.T) {
	if _, err := NewMemory(Config{Window: -time.Second}); err == nil {
		t.Fatal("negative window accepted")
	}
	m, err := NewMemory(Config{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Allow(nil, auth.LoginAttempt{Email: "a", Source: "b"}); err == nil {
		t.Fatal("nil context accepted")
	}
	if _, err := m.Allow(context.Background(), auth.LoginAttempt{}); err == nil {
		t.Fatal("invalid attempt accepted")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := m.Allow(ctx, auth.LoginAttempt{Email: "a", Source: "b"}); err == nil {
		t.Fatal("canceled context accepted")
	}
	before := len(m.buckets)
	if _, err := m.Allow(context.Background(), auth.LoginAttempt{Email: strings.Repeat("a", maxEmailLength+1), Source: "b"}); err == nil {
		t.Fatal("oversized email accepted")
	}
	if len(m.buckets) != before {
		t.Fatalf("oversized attempt changed map size from %d to %d", before, len(m.buckets))
	}
}

func TestMemoryHashesKeysAndFailsClosedAtCapacity(t *testing.T) {
	clock := &fakeClock{now: time.Unix(100, 0)}
	m := testMemory(t, Config{Window: time.Minute, CombinationLimit: 5, SourceLimit: 5, MaxEntries: 2}, clock)
	if _, err := m.Allow(context.Background(), auth.LoginAttempt{Email: "secret@example.com", Source: "secret-source"}); err != nil {
		t.Fatal(err)
	}
	if len(m.buckets) != 2 {
		t.Fatalf("bucket count=%d", len(m.buckets))
	}
	for key := range m.buckets {
		if strings.Contains(string(key[:]), "secret") {
			t.Fatal("plaintext key stored")
		}
	}
	before := len(m.buckets)
	if retry, err := m.Allow(context.Background(), auth.LoginAttempt{Email: "new@example.com", Source: "new-source"}); err != nil || retry <= 0 {
		t.Fatalf("capacity should fail closed retry=%v err=%v", retry, err)
	}
	if len(m.buckets) != before {
		t.Fatalf("capacity grew map from %d to %d", before, len(m.buckets))
	}
}

func TestMemoryConcurrentLimit(t *testing.T) {
	m, err := NewMemory(Config{Window: time.Minute, CombinationLimit: 5, SourceLimit: 1000, MaxEntries: 1000})
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	allowed := 0
	for i := 0; i < 100; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			retry, err := m.Allow(context.Background(), auth.LoginAttempt{Email: "same", Source: "same"})
			if err != nil {
				t.Errorf("Allow: %v", err)
				return
			}
			if retry == 0 {
				mu.Lock()
				allowed++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if allowed != 5 {
		t.Fatalf("allowed=%d, want 5", allowed)
	}
}
