package health

import (
	"context"
	"fmt"
	"sync"
)

type Status string

const (
	StatusUp   Status = "up"
	StatusDown Status = "down"
)

type Check func(context.Context) error

type CheckResult struct {
	Status Status
	Err    error
}

type Report struct {
	Status Status
	Checks map[string]CheckResult
}

type Registry struct {
	mu           sync.RWMutex
	checks       map[string]Check
	shuttingDown bool
}

func NewRegistry() *Registry {
	return &Registry{checks: make(map[string]Check)}
}

func (r *Registry) Register(name string, check Check) error {
	if name == "" || check == nil {
		return fmt.Errorf("health check name and function are required")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.checks[name]; exists {
		return fmt.Errorf("health check %q already registered", name)
	}
	r.checks[name] = check
	return nil
}

func (r *Registry) BeginShutdown() {
	r.mu.Lock()
	r.shuttingDown = true
	r.mu.Unlock()
}

func (r *Registry) Liveness() Report {
	return Report{Status: StatusUp, Checks: map[string]CheckResult{}}
}

func (r *Registry) Readiness(ctx context.Context) Report {
	r.mu.RLock()
	if r.shuttingDown {
		r.mu.RUnlock()
		return Report{Status: StatusDown, Checks: map[string]CheckResult{}}
	}
	checks := make(map[string]Check, len(r.checks))
	for name, check := range r.checks {
		checks[name] = check
	}
	r.mu.RUnlock()

	report := Report{Status: StatusUp, Checks: make(map[string]CheckResult, len(checks))}
	for name, check := range checks {
		err := check(ctx)
		status := StatusUp
		if err != nil {
			status = StatusDown
			report.Status = StatusDown
		}
		report.Checks[name] = CheckResult{Status: status, Err: err}
	}
	return report
}
