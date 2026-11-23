package app_test

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/peterydd/tenon/app"
)

type fakeComponent struct {
	name     string
	mu       *sync.Mutex
	events   *[]string
	startErr error
	stopErr  error
	runErr   chan error
}

func (f *fakeComponent) Name() string { return f.name }

func (f *fakeComponent) Start(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	*f.events = append(*f.events, "start:"+f.name)
	return f.startErr
}

func (f *fakeComponent) Stop(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	*f.events = append(*f.events, "stop:"+f.name)
	return f.stopErr
}

func (f *fakeComponent) Run(ctx context.Context) error {
	select {
	case err := <-f.runErr:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func TestRunStopsComponentsInReverseOrder(t *testing.T) {
	var mu sync.Mutex
	events := []string{}
	ctx, cancel := context.WithCancel(context.Background())
	a := app.New(
		&fakeComponent{name: "one", mu: &mu, events: &events},
		&fakeComponent{name: "two", mu: &mu, events: &events},
	)
	cancel()
	if err := a.Run(ctx); err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	want := []string{"start:one", "start:two", "stop:two", "stop:one"}
	if !reflect.DeepEqual(events, want) {
		t.Fatalf("events = %v, want %v", events, want)
	}
}

func TestRunRollsBackAfterStartFailure(t *testing.T) {
	var mu sync.Mutex
	events := []string{}
	startErr := errors.New("bind failed")
	a := app.New(
		&fakeComponent{name: "one", mu: &mu, events: &events},
		&fakeComponent{name: "two", mu: &mu, events: &events, startErr: startErr},
	)
	err := a.Run(context.Background())
	if !errors.Is(err, startErr) {
		t.Fatalf("Run() error = %v, want wrapped start error", err)
	}
	want := []string{"start:one", "start:two", "stop:one"}
	if !reflect.DeepEqual(events, want) {
		t.Fatalf("events = %v, want %v", events, want)
	}
}

func TestRunPropagatesRunnerErrorAndStopsAllComponents(t *testing.T) {
	var mu sync.Mutex
	events := []string{}
	runErr := errors.New("serve failed")
	runner := &fakeComponent{name: "server", mu: &mu, events: &events, runErr: make(chan error, 1)}
	runner.runErr <- runErr
	a := app.New(runner, &fakeComponent{name: "store", mu: &mu, events: &events})
	err := a.Run(context.Background())
	if !errors.Is(err, runErr) {
		t.Fatalf("Run() error = %v, want wrapped runner error", err)
	}
	want := []string{"start:server", "start:store", "stop:store", "stop:server"}
	if !reflect.DeepEqual(events, want) {
		t.Fatalf("events = %v, want %v", events, want)
	}
}

func TestWithShutdownTimeoutRejectsNonPositiveDuration(t *testing.T) {
	if _, err := app.NewWithOptions(nil, app.WithShutdownTimeout(0)); err == nil {
		t.Fatal("NewWithOptions() error = nil, want validation error")
	}
}

type blockingStop struct {
	name   string
	mu     *sync.Mutex
	events *[]string
}

func (b *blockingStop) Name() string { return b.name }

func (b *blockingStop) Start(context.Context) error { return nil }

func (b *blockingStop) Stop(ctx context.Context) error {
	b.mu.Lock()
	*b.events = append(*b.events, "stop:"+b.name)
	b.mu.Unlock()
	<-ctx.Done()
	return ctx.Err()
}

func TestStopUsesConfiguredDeadline(t *testing.T) {
	var mu sync.Mutex
	events := []string{}
	component := &blockingStop{name: "slow", mu: &mu, events: &events}
	a, err := app.NewWithOptions([]app.Component{component}, app.WithShutdownTimeout(20*time.Millisecond))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := a.Run(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Run() error = %v, want deadline exceeded", err)
	}
}

type contextIgnoringStop struct {
	name    string
	release <-chan struct{}
}

func (c *contextIgnoringStop) Name() string { return c.name }

func (c *contextIgnoringStop) Start(context.Context) error { return nil }

func (c *contextIgnoringStop) Stop(context.Context) error {
	<-c.release
	return nil
}

func TestStopTimeoutContinuesClosingEarlierComponents(t *testing.T) {
	var mu sync.Mutex
	events := []string{}
	release := make(chan struct{})
	stuck := &contextIgnoringStop{name: "stuck", release: release}
	regular := &fakeComponent{name: "regular", mu: &mu, events: &events}
	a, err := app.NewWithOptions(
		[]app.Component{regular, stuck},
		app.WithShutdownTimeout(20*time.Millisecond),
	)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err = a.Run(ctx)
	close(release)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Run() error = %v, want deadline exceeded", err)
	}
	if !reflect.DeepEqual(events, []string{"start:regular", "stop:regular"}) {
		t.Fatalf("events = %v, want regular component stopped", events)
	}
}

func TestStopErrorsAreJoined(t *testing.T) {
	var mu sync.Mutex
	events := []string{}
	errOne := errors.New("one failed")
	errTwo := errors.New("two failed")
	ctx, cancel := context.WithCancel(context.Background())
	a := app.New(
		&fakeComponent{name: "one", mu: &mu, events: &events, stopErr: errOne},
		&fakeComponent{name: "two", mu: &mu, events: &events, stopErr: errTwo},
	)
	cancel()
	err := a.Run(ctx)
	if !errors.Is(err, errOne) || !errors.Is(err, errTwo) {
		t.Fatalf("Run() error = %v, want both stop errors", err)
	}
}
