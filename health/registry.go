// Package health reports process liveness and dependency readiness.
package health

import (
	"context"
	"fmt"
	"sync"
)

// Status is the aggregate or individual health state.
type Status string

const (
	// StatusUp indicates that the process or dependency is available.
	StatusUp Status = "up"
	// StatusDown indicates that the process or dependency is unavailable.
	StatusDown Status = "down"
)

// Check evaluates one readiness dependency.
type Check func(context.Context) error

// CheckResult describes one dependency check execution.
type CheckResult struct {
	// Status is up when the check returned nil and down otherwise.
	Status Status
	// Err retains the dependency error for internal diagnostics.
	Err error
}

// Report contains aggregate status and results keyed by dependency name.
type Report struct {
	// Status is down when any check fails or shutdown has begun.
	Status Status
	// Checks contains the individual dependency results.
	Checks map[string]CheckResult
}

// Registry stores readiness checks and the process shutdown state.
type Registry struct {
	mu           sync.RWMutex
	checks       map[string]Check
	shuttingDown bool
}

// NewRegistry constructs an empty live and ready registry.
func NewRegistry() *Registry {
	return &Registry{checks: make(map[string]Check)}
}

// Register adds a uniquely named readiness check.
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

// BeginShutdown makes readiness fail without affecting liveness.
func (r *Registry) BeginShutdown() {
	r.mu.Lock()
	r.shuttingDown = true
	r.mu.Unlock()
}

// Liveness reports whether the current process can answer requests.
func (r *Registry) Liveness() Report {
	return Report{Status: StatusUp, Checks: map[string]CheckResult{}}
}

// Readiness executes registered dependency checks unless shutdown has begun.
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
	r.mu.RLock()
	if r.shuttingDown {
		report.Status = StatusDown
	}
	r.mu.RUnlock()
	return report
}
