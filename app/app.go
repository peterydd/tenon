package app

import (
	"context"
	"errors"
	"fmt"
	"time"
)

type App struct {
	components      []Component
	shutdownTimeout time.Duration
}

func New(components ...Component) *App {
	return &App{
		components:      append([]Component(nil), components...),
		shutdownTimeout: defaultShutdownTimeout,
	}
}

func NewWithOptions(components []Component, opts ...Option) (*App, error) {
	a := New(components...)
	for _, opt := range opts {
		if err := opt(a); err != nil {
			return nil, err
		}
	}
	return a, nil
}

func (a *App) Add(components ...Component) {
	a.components = append(a.components, components...)
}

func (a *App) Run(ctx context.Context) error {
	if ctx == nil {
		return errors.New("run context must not be nil")
	}

	started := make([]Component, 0, len(a.components))
	for _, component := range a.components {
		if component == nil {
			return errors.Join(errors.New("component must not be nil"), a.stop(started))
		}
		if err := component.Start(ctx); err != nil {
			return errors.Join(fmt.Errorf("start %s: %w", component.Name(), err), a.stop(started))
		}
		started = append(started, component)
	}

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	errCh := make(chan error, len(started))
	runnerCount := 0
	for _, component := range started {
		runner, ok := component.(Runner)
		if !ok {
			continue
		}
		runnerCount++
		go monitorRunner(runCtx, component, runner, errCh)
	}

	var runErr error
	if runnerCount == 0 {
		<-ctx.Done()
	} else {
		select {
		case <-ctx.Done():
		case runErr = <-errCh:
		}
	}
	cancel()

	return errors.Join(runErr, a.stop(started))
}

func monitorRunner(ctx context.Context, component Component, runner Runner, errCh chan<- error) {
	err := runner.Run(ctx)
	if err == nil && ctx.Err() == nil {
		err = ErrRunnerExited
	}
	if err != nil && !errors.Is(err, context.Canceled) {
		errCh <- fmt.Errorf("run %s: %w", component.Name(), err)
		return
	}
	errCh <- nil
}

func (a *App) stop(started []Component) error {
	var result error
	for index := len(started) - 1; index >= 0; index-- {
		component := started[index]
		stopCtx, cancel := context.WithTimeout(context.Background(), a.shutdownTimeout)
		err := component.Stop(stopCtx)
		if stopCtx.Err() != nil {
			err = errors.Join(err, stopCtx.Err())
		}
		cancel()
		if err != nil {
			result = errors.Join(result, fmt.Errorf("stop %s: %w", component.Name(), err))
		}
	}
	return result
}
