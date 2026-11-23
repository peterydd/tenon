# Tenon Foundation Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Build Tenon's dependency-light foundation: application lifecycle, stable errors, layered configuration, contextual structured logging, and readiness checks.

**Architecture:** The foundation is a single Go module with small public packages and no HTTP, ORM, or telemetry SDK dependency. Components are explicitly constructed, started in registration order, and stopped in reverse order; all request or process state travels through `context.Context` or explicit values.

**Tech Stack:** Go 1.26+, standard library, Koanf v2, go-playground/validator v10, GitHub Actions.

**Spec:** [Tenon framework design](../specs/2026-11-23-tenon-design.md).

## Global Constraints

- Module path is exactly `github.com/peterydd/tenon`.
- Minimum supported Go version is `1.26`; CI covers `1.26.x` and `1.27.x`.
- The foundation must not depend on Gin, GORM, OpenTelemetry, Prometheus, or a dependency injection container.
- Constructors and dependencies remain explicit; no mutable package-level singleton is allowed.
- Shutdown happens in reverse start order, each stop call has a timeout, and all stop errors are retained with `errors.Join`.
- Configuration precedence is defaults, YAML, environment variables, then explicit overrides.
- Nested environment keys use a double underscore: `TENON_HTTP__ADDR` maps to `http.addr`; a single underscore remains part of a key.
- Logging uses `log/slog`; the default sensitive keys are `authorization`, `password`, `secret`, `token`, and `refresh_token`.
- All new behavior follows red-green-refactor and each task ends with `go test -race ./...` plus `go vet ./...`.
- Do not add Redis, queues, scheduling, HTTP transport, database adapters, authentication, or code generation in this phase.
- Execute the plan from `/Users/peterydd/Codes/peterydd/tenon`; every path below is relative to that repository root.

## File Map

| File | Responsibility |
|---|---|
| `.gitignore` | Excludes local build, coverage, editor, and environment artifacts |
| `docs/superpowers/specs/2026-11-23-tenon-design.md` | Confirmed architecture and v0.1 acceptance criteria |
| `docs/superpowers/plans/2026-11-23-tenon-v0.1-roadmap.md` | Six-phase delivery order and cross-phase gates |
| `docs/superpowers/plans/2026-11-23-tenon-foundation.md` | Executable plan for the current phase |
| `go.mod` | Module identity, Go version, direct dependencies |
| `go.sum` | Reproducible dependency checksums |
| `app/component.go` | Lifecycle interfaces and sentinel errors |
| `app/options.go` | Validated application options |
| `app/app.go` | Start, run, rollback, and reverse shutdown orchestration |
| `app/app_test.go` | Lifecycle ordering, failure, runtime error, and timeout tests |
| `apperr/error.go` | Stable application error with safe detail and wrapped cause |
| `apperr/error_test.go` | Error matching, unwrapping, and fallback tests |
| `config/options.go` | Loader input and source conventions |
| `config/loader.go` | Koanf source merge, decode, and struct validation |
| `config/loader_test.go` | Source precedence, environment mapping, and validation tests |
| `logging/context.go` | Request, user, and trace identifiers in context |
| `logging/logger.go` | JSON/text slog construction and key redaction |
| `logging/logger_test.go` | Structured output, contextual fields, and redaction tests |
| `health/registry.go` | Check registration, liveness, readiness, and shutdown state |
| `health/registry_test.go` | Healthy, failed, duplicate, and shutdown tests |
| `examples/foundation/main.go` | Explicit wiring example that compiles in CI |
| `.github/workflows/ci.yml` | Go version matrix, tests, race detector, and vet |
| `README.md` | Project purpose, package map, and foundation example |

---

### Task 0: Repository Bootstrap and Design Record

**Files:**
- Create: `.gitignore`
- Create: `docs/superpowers/specs/2026-11-23-tenon-design.md`
- Create: `docs/superpowers/plans/2026-11-23-tenon-v0.1-roadmap.md`
- Create: `docs/superpowers/plans/2026-11-23-tenon-foundation.md`

**Interfaces:**
- Consumes: the three reviewed artifacts in `/Users/peterydd/Docs/Codex/2026-11-23/wo/outputs`.
- Produces: a local Git repository on branch `main` with the approved design and executable plans under version control.

- [x] **Step 1: Create and initialize the repository**

Run from `/Users/peterydd/Codes/peterydd`:

```bash
mkdir -p tenon
cd tenon
git init -b main
```

Expected: `git branch --show-current` prints `main`.

- [x] **Step 2: Add the repository ignore rules**

Create `.gitignore` with exactly:

```gitignore
.DS_Store
.idea/
.vscode/
.env
bin/
coverage.out
dist/
```

- [x] **Step 3: Store the approved design and plans in the repository**

Create `docs/superpowers/specs` and `docs/superpowers/plans`, then copy the reviewed artifacts without changing their content:

```text
/Users/peterydd/Docs/Codex/2026-11-23/wo/outputs/tenon-design.md
  -> docs/superpowers/specs/2026-11-23-tenon-design.md
/Users/peterydd/Docs/Codex/2026-11-23/wo/outputs/tenon-v0.1-roadmap.md
  -> docs/superpowers/plans/2026-11-23-tenon-v0.1-roadmap.md
/Users/peterydd/Docs/Codex/2026-11-23/wo/outputs/tenon-foundation-implementation-plan.md
  -> docs/superpowers/plans/2026-11-23-tenon-foundation.md
```

After copying, update links inside the repository copies only:

- The roadmap's design link becomes `../specs/2026-11-23-tenon-design.md`.
- The roadmap's foundation link becomes `./2026-11-23-tenon-foundation.md`.
- The foundation plan's spec link becomes `../specs/2026-11-23-tenon-design.md`.

- [x] **Step 4: Verify the design record and commit**

Run:

```bash
test -s docs/superpowers/specs/2026-11-23-tenon-design.md
test -s docs/superpowers/plans/2026-11-23-tenon-v0.1-roadmap.md
test -s docs/superpowers/plans/2026-11-23-tenon-foundation.md
git diff --check
git add .gitignore docs
git commit -m "docs: record Tenon design and implementation plans"
git status --short
```

Expected: all three files are non-empty, `git diff --check` exits `0`, the commit succeeds, and the final status output is empty.

---

### Task 1: Application Lifecycle

**Files:**
- Create: `go.mod`
- Create: `app/component.go`
- Create: `app/options.go`
- Create: `app/app.go`
- Test: `app/app_test.go`

**Interfaces:**
- Consumes: only `context`, `errors`, `fmt`, and `time` from the standard library.
- Produces: `app.Component`, optional `app.Runner`, `app.New(...Option) *App`, `app.WithShutdownTimeout(time.Duration) Option`, and `(*App).Run(context.Context) error`.

- [x] **Step 1: Initialize the module and write lifecycle tests**

Create `go.mod`:

```go
module github.com/peterydd/tenon

go 1.26
```

Create `app/app_test.go` with a deterministic fake:

```go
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
```

- [x] **Step 2: Run the lifecycle tests and verify the red state**

Run:

```bash
go test ./app -run 'TestRun|TestWithShutdown' -count=1
```

Expected: compilation fails because `app.Component`, `app.New`, `app.NewWithOptions`, and `app.WithShutdownTimeout` do not exist.

- [x] **Step 3: Define lifecycle interfaces and options**

Create `app/component.go`:

```go
package app

import (
	"context"
	"errors"
)

var ErrRunnerExited = errors.New("component runner exited without error")

type Component interface {
	Name() string
	Start(context.Context) error
	Stop(context.Context) error
}

type Runner interface {
	Run(context.Context) error
}
```

Create `app/options.go`:

```go
package app

import (
	"fmt"
	"time"
)

const defaultShutdownTimeout = 10 * time.Second

type Option func(*App) error

func WithShutdownTimeout(timeout time.Duration) Option {
	return func(a *App) error {
		if timeout <= 0 {
			return fmt.Errorf("shutdown timeout must be positive: %s", timeout)
		}
		a.shutdownTimeout = timeout
		return nil
	}
}
```

- [x] **Step 4: Implement ordered startup, runner monitoring, rollback, and reverse shutdown**

Create `app/app.go` with this behavior:

```go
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
	errCh := make(chan error, len(started))
	runnerCount := 0
	for _, component := range started {
		runner, ok := component.(Runner)
		if !ok {
			continue
		}
		runnerCount++
		go func(component Component, runner Runner) {
			err := runner.Run(runCtx)
			if err == nil && runCtx.Err() == nil {
				err = ErrRunnerExited
			}
			if err != nil && !errors.Is(err, context.Canceled) {
				errCh <- fmt.Errorf("run %s: %w", component.Name(), err)
				return
			}
			errCh <- nil
		}(component, runner)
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
```

- [x] **Step 5: Run the package tests including the shutdown deadline case**

Run:

```bash
go test -race ./app -count=1
```

Expected: all lifecycle tests pass with no race report.

- [x] **Step 6: Run repository checks and commit**

Run:

```bash
go test -race ./...
go vet ./...
```

Expected: both commands exit `0`.

Commit:

```bash
git add go.mod app
git commit -m "feat(app): add application lifecycle"
```

---

### Task 2: Stable Application Errors

**Files:**
- Create: `apperr/error.go`
- Test: `apperr/error_test.go`

**Interfaces:**
- Consumes: standard `errors` and `fmt` only.
- Produces: `apperr.Error`, `apperr.New`, `apperr.Wrap`, and `apperr.As` for later HTTP error encoding.

- [x] **Step 1: Write failing tests for safe fields and wrapped causes**

Create `apperr/error_test.go`:

```go
package apperr_test

import (
	"errors"
	"testing"

	"github.com/peterydd/tenon/apperr"
)

func TestWrapPreservesCauseAndSafeFields(t *testing.T) {
	cause := errors.New("duplicate key value violates users_email_key")
	err, buildErr := apperr.Wrap(cause, "user_conflict", 409, "User conflict", "email is already registered")
	if buildErr != nil {
		t.Fatal(buildErr)
	}
	if !errors.Is(err, cause) {
		t.Fatal("wrapped error does not preserve cause")
	}
	got, ok := apperr.As(err)
	if !ok {
		t.Fatal("As() did not recognize application error")
	}
	if got.Code != "user_conflict" || got.Status != 409 || got.Title != "User conflict" || got.Detail != "email is already registered" {
		t.Fatalf("unexpected fields: %#v", got)
	}
}

func TestAsReturnsFalseForOrdinaryError(t *testing.T) {
	if _, ok := apperr.As(errors.New("plain")); ok {
		t.Fatal("As() = true for ordinary error")
	}
}

func TestNewRejectsInvalidInput(t *testing.T) {
	cases := []struct {
		name   string
		code   string
		status int
	}{
		{name: "empty code", status: 400},
		{name: "status below range", code: "bad", status: 99},
		{name: "status above range", code: "bad", status: 600},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := apperr.New(tc.code, tc.status, "title", "detail"); err == nil {
				t.Fatal("New() error = nil")
			}
		})
	}
}
```

- [x] **Step 2: Run tests and verify they fail because the package is absent**

Run: `go test ./apperr -count=1`

Expected: compilation fails because the `apperr` API does not exist.

- [x] **Step 3: Implement the application error type**

Create `apperr/error.go`:

```go
package apperr

import (
	"errors"
	"fmt"
	"strings"
)

type Error struct {
	Code   string
	Status int
	Title  string
	Detail string
	cause  error
}

func New(code string, status int, title, detail string) (*Error, error) {
	return build(nil, code, status, title, detail)
}

func Wrap(cause error, code string, status int, title, detail string) (*Error, error) {
	return build(cause, code, status, title, detail)
}

func build(cause error, code string, status int, title, detail string) (*Error, error) {
	if strings.TrimSpace(code) == "" {
		return nil, errors.New("application error code must not be empty")
	}
	if status < 100 || status > 599 {
		return nil, fmt.Errorf("application error status out of range: %d", status)
	}
	return &Error{Code: code, Status: status, Title: title, Detail: detail, cause: cause}, nil
}

func (e *Error) Error() string {
	if e.cause != nil {
		return fmt.Sprintf("%s: %v", e.Code, e.cause)
	}
	return e.Code
}

func (e *Error) Unwrap() error { return e.cause }

func As(err error) (*Error, bool) {
	var target *Error
	if !errors.As(err, &target) {
		return nil, false
	}
	return target, true
}
```

- [x] **Step 4: Verify behavior and commit**

Run:

```bash
go test -race ./apperr -count=1
go test -race ./...
go vet ./...
```

Expected: all commands exit `0`.

Commit:

```bash
git add apperr
git commit -m "feat(apperr): add stable application errors"
```

---

### Task 3: Layered Configuration Loader

**Files:**
- Modify: `go.mod`
- Create: `go.sum`
- Create: `config/options.go`
- Create: `config/loader.go`
- Test: `config/loader_test.go`

**Interfaces:**
- Consumes: Koanf providers for maps, files, and environment variables; Koanf YAML parser; validator v10.
- Produces: `config.Options` and `config.Load(target any, opts Options) error`.

- [x] **Step 1: Add configuration dependencies**

Run:

```bash
go get github.com/knadh/koanf/v2@latest
go get github.com/knadh/koanf/parsers/yaml@latest
go get github.com/knadh/koanf/providers/confmap@latest
go get github.com/knadh/koanf/providers/env@latest
go get github.com/knadh/koanf/providers/file@latest
go get github.com/go-playground/validator/v10@latest
```

Expected: `go.mod` and `go.sum` contain pinned resolved versions.

- [x] **Step 2: Write precedence and validation tests**

Create `config/loader_test.go`:

```go
package config_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/peterydd/tenon/config"
)

type testConfig struct {
	HTTP struct {
		Addr string `koanf:"addr" validate:"required"`
		Port int    `koanf:"port" validate:"min=1,max=65535"`
	} `koanf:"http"`
}

func TestLoadAppliesSourcesInDocumentedOrder(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("http:\n  addr: yaml\n  port: 8081\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TENON_HTTP__ADDR", "environment")
	t.Setenv("TENON_HTTP__PORT", "8082")

	var got testConfig
	err := config.Load(&got, config.Options{
		Defaults:  map[string]any{"http.addr": "default", "http.port": 8080},
		YAMLFile:  path,
		EnvPrefix: "TENON_",
		Overrides: map[string]any{"http.port": 9090},
	})
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if got.HTTP.Addr != "environment" || got.HTTP.Port != 9090 {
		t.Fatalf("config = %#v", got)
	}
}

func TestLoadMapsDoubleUnderscoreToNestedKey(t *testing.T) {
	t.Setenv("TENON_DATABASE__MAX_IDLE_CONNS", "7")
	type databaseConfig struct {
		Database struct {
			MaxIdleConns int `koanf:"max_idle_conns"`
		} `koanf:"database"`
	}
	var got databaseConfig
	if err := config.Load(&got, config.Options{EnvPrefix: "TENON_"}); err != nil {
		t.Fatal(err)
	}
	if got.Database.MaxIdleConns != 7 {
		t.Fatalf("MaxIdleConns = %d, want 7", got.Database.MaxIdleConns)
	}
}

func TestLoadReturnsValidationError(t *testing.T) {
	var got testConfig
	err := config.Load(&got, config.Options{Defaults: map[string]any{"http.port": 8080}})
	if err == nil || !strings.Contains(err.Error(), "HTTP.Addr") {
		t.Fatalf("Load() error = %v, want required field error", err)
	}
}

func TestLoadRejectsMissingExplicitYAMLFile(t *testing.T) {
	var got testConfig
	err := config.Load(&got, config.Options{YAMLFile: filepath.Join(t.TempDir(), "missing.yaml")})
	if err == nil || !strings.Contains(err.Error(), "load YAML") {
		t.Fatalf("Load() error = %v", err)
	}
}
```

- [x] **Step 3: Run tests and verify missing API failures**

Run: `go test ./config -count=1`

Expected: compilation fails because `config.Options` and `config.Load` do not exist.

- [x] **Step 4: Implement options and source merging**

Create `config/options.go`:

```go
package config

type Options struct {
	Defaults  map[string]any
	YAMLFile  string
	EnvPrefix string
	Overrides map[string]any
}
```

Create `config/loader.go`:

```go
package config

import (
	"fmt"
	"strings"

	"github.com/go-playground/validator/v10"
	"github.com/knadh/koanf/parsers/yaml"
	"github.com/knadh/koanf/providers/confmap"
	"github.com/knadh/koanf/providers/env"
	"github.com/knadh/koanf/providers/file"
	"github.com/knadh/koanf/v2"
)

func Load(target any, opts Options) error {
	if target == nil {
		return fmt.Errorf("configuration target must not be nil")
	}
	k := koanf.New(".")
	if len(opts.Defaults) > 0 {
		if err := k.Load(confmap.Provider(opts.Defaults, "."), nil); err != nil {
			return fmt.Errorf("load defaults: %w", err)
		}
	}
	if opts.YAMLFile != "" {
		if err := k.Load(file.Provider(opts.YAMLFile), yaml.Parser()); err != nil {
			return fmt.Errorf("load YAML %q: %w", opts.YAMLFile, err)
		}
	}
	if opts.EnvPrefix != "" {
		provider := env.Provider(opts.EnvPrefix, ".", func(key string) string {
			key = strings.TrimPrefix(key, opts.EnvPrefix)
			return strings.ToLower(strings.ReplaceAll(key, "__", "."))
		})
		if err := k.Load(provider, nil); err != nil {
			return fmt.Errorf("load environment: %w", err)
		}
	}
	if len(opts.Overrides) > 0 {
		if err := k.Load(confmap.Provider(opts.Overrides, "."), nil); err != nil {
			return fmt.Errorf("load overrides: %w", err)
		}
	}
	if err := k.Unmarshal("", target); err != nil {
		return fmt.Errorf("decode configuration: %w", err)
	}
	validate := validator.New(validator.WithRequiredStructEnabled())
	if err := validate.Struct(target); err != nil {
		return fmt.Errorf("validate configuration: %w", err)
	}
	return nil
}
```

- [x] **Step 5: Verify precedence, validation, and repository checks**

Run:

```bash
go test -race ./config -count=1
go test -race ./...
go vet ./...
go mod tidy
go mod tidy -diff
```

Expected: tests and vet exit `0`; `go mod tidy -diff` produces no output and exits `0`.

- [x] **Step 6: Commit configuration support**

```bash
git add go.mod go.sum config
git commit -m "feat(config): add layered validated configuration"
```

---

### Task 4: Contextual Structured Logging

**Files:**
- Create: `logging/context.go`
- Create: `logging/logger.go`
- Test: `logging/logger_test.go`

**Interfaces:**
- Consumes: standard `context`, `io`, and `log/slog` only.
- Produces: `logging.New(io.Writer, Options) (*slog.Logger, error)`, context identifier setters, and `logging.FromContext(context.Context, *slog.Logger) *slog.Logger`.

- [x] **Step 1: Write failing structured logging tests**

Create `logging/logger_test.go`:

```go
package logging_test

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"testing"

	"github.com/peterydd/tenon/logging"
)

func decodeLine(t *testing.T, buffer *bytes.Buffer) map[string]any {
	t.Helper()
	var got map[string]any
	if err := json.Unmarshal(buffer.Bytes(), &got); err != nil {
		t.Fatalf("decode log: %v; output=%q", err, buffer.String())
	}
	return got
}

func TestFromContextAddsCorrelationFields(t *testing.T) {
	var output bytes.Buffer
	logger, err := logging.New(&output, logging.Options{Format: logging.FormatJSON})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	ctx = logging.WithRequestID(ctx, "req-1")
	ctx = logging.WithTraceID(ctx, "trace-1")
	ctx = logging.WithUserID(ctx, "user-1")
	logging.FromContext(ctx, logger).Info("handled")
	got := decodeLine(t, &output)
	for key, want := range map[string]string{"request_id": "req-1", "trace_id": "trace-1", "user_id": "user-1"} {
		if got[key] != want {
			t.Fatalf("%s = %v, want %q", key, got[key], want)
		}
	}
}

func TestNewRedactsDefaultSensitiveKeysCaseInsensitively(t *testing.T) {
	var output bytes.Buffer
	logger, err := logging.New(&output, logging.Options{Format: logging.FormatJSON})
	if err != nil {
		t.Fatal(err)
	}
	logger.Info("login", slog.String("Authorization", "Bearer private"), slog.String("password", "private"))
	got := decodeLine(t, &output)
	if got["Authorization"] != "[REDACTED]" || got["password"] != "[REDACTED]" {
		t.Fatalf("sensitive fields were not redacted: %#v", got)
	}
}

func TestNewRejectsUnknownFormat(t *testing.T) {
	if _, err := logging.New(&bytes.Buffer{}, logging.Options{Format: "xml"}); err == nil {
		t.Fatal("New() error = nil")
	}
}
```

- [x] **Step 2: Run tests and verify the package is missing**

Run: `go test ./logging -count=1`

Expected: compilation fails because the logging API does not exist.

- [x] **Step 3: Implement typed context correlation fields**

Create `logging/context.go`:

```go
package logging

import (
	"context"
	"log/slog"
)

type contextKey uint8

const (
	requestIDKey contextKey = iota
	traceIDKey
	userIDKey
)

func WithRequestID(ctx context.Context, value string) context.Context {
	return context.WithValue(ctx, requestIDKey, value)
}
func WithTraceID(ctx context.Context, value string) context.Context {
	return context.WithValue(ctx, traceIDKey, value)
}
func WithUserID(ctx context.Context, value string) context.Context {
	return context.WithValue(ctx, userIDKey, value)
}

func FromContext(ctx context.Context, base *slog.Logger) *slog.Logger {
	if base == nil {
		base = slog.Default()
	}
	attributes := make([]any, 0, 6)
	for _, item := range []struct {
		key   contextKey
		label string
	}{{requestIDKey, "request_id"}, {traceIDKey, "trace_id"}, {userIDKey, "user_id"}} {
		if value, ok := ctx.Value(item.key).(string); ok && value != "" {
			attributes = append(attributes, item.label, value)
		}
	}
	return base.With(attributes...)
}
```

- [x] **Step 4: Implement logger construction and redaction**

Create `logging/logger.go`:

```go
package logging

import (
	"fmt"
	"io"
	"log/slog"
	"strings"
)

type Format string

const (
	FormatJSON Format = "json"
	FormatText Format = "text"
)

type Options struct {
	Format     Format
	Level      slog.Leveler
	AddSource  bool
	RedactKeys []string
}

var defaultRedactKeys = []string{"authorization", "password", "secret", "token", "refresh_token"}

func New(writer io.Writer, opts Options) (*slog.Logger, error) {
	if writer == nil {
		return nil, fmt.Errorf("log writer must not be nil")
	}
	if opts.Format == "" {
		opts.Format = FormatJSON
	}
	keys := append(append([]string{}, defaultRedactKeys...), opts.RedactKeys...)
	redacted := make(map[string]struct{}, len(keys))
	for _, key := range keys {
		redacted[strings.ToLower(key)] = struct{}{}
	}
	handlerOptions := &slog.HandlerOptions{
		Level:     opts.Level,
		AddSource: opts.AddSource,
		ReplaceAttr: func(_ []string, attr slog.Attr) slog.Attr {
			if _, ok := redacted[strings.ToLower(attr.Key)]; ok {
				return slog.String(attr.Key, "[REDACTED]")
			}
			return attr
		},
	}
	var handler slog.Handler
	switch opts.Format {
	case FormatJSON:
		handler = slog.NewJSONHandler(writer, handlerOptions)
	case FormatText:
		handler = slog.NewTextHandler(writer, handlerOptions)
	default:
		return nil, fmt.Errorf("unsupported log format %q", opts.Format)
	}
	return slog.New(handler), nil
}
```

- [x] **Step 5: Verify logs and commit**

Run:

```bash
go test -race ./logging -count=1
go test -race ./...
go vet ./...
```

Expected: all commands exit `0`; no test output contains the unredacted string `Bearer private`.

Commit:

```bash
git add logging
git commit -m "feat(logging): add contextual structured logging"
```

---

### Task 5: Health Registry

**Files:**
- Create: `health/registry.go`
- Test: `health/registry_test.go`

**Interfaces:**
- Consumes: standard `context`, `fmt`, and `sync` only.
- Produces: `health.Check`, `health.Registry`, `health.Report`, `health.StatusUp`, `health.StatusDown`, and methods `Register`, `Liveness`, `Readiness`, and `BeginShutdown`.

- [x] **Step 1: Write failing health behavior tests**

Create `health/registry_test.go`:

```go
package health_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/peterydd/tenon/health"
)

func TestReadinessReportsAllChecks(t *testing.T) {
	r := health.NewRegistry()
	if err := r.Register("database", func(context.Context) error { return nil }); err != nil {
		t.Fatal(err)
	}
	cacheErr := errors.New("cache unavailable")
	if err := r.Register("cache", func(context.Context) error { return cacheErr }); err != nil {
		t.Fatal(err)
	}
	report := r.Readiness(context.Background())
	if report.Status != health.StatusDown || report.Checks["database"].Status != health.StatusUp || !errors.Is(report.Checks["cache"].Err, cacheErr) {
		t.Fatalf("unexpected report: %#v", report)
	}
}

func TestBeginShutdownMakesReadinessFailWithoutCallingChecks(t *testing.T) {
	r := health.NewRegistry()
	called := false
	if err := r.Register("database", func(context.Context) error { called = true; return nil }); err != nil {
		t.Fatal(err)
	}
	r.BeginShutdown()
	report := r.Readiness(context.Background())
	if report.Status != health.StatusDown || called {
		t.Fatalf("report=%#v called=%v", report, called)
	}
	if r.Liveness().Status != health.StatusUp {
		t.Fatal("liveness must remain up while process is running")
	}
}

func TestRegisterRejectsDuplicateName(t *testing.T) {
	r := health.NewRegistry()
	check := func(context.Context) error { return nil }
	if err := r.Register("database", check); err != nil {
		t.Fatal(err)
	}
	if err := r.Register("database", check); err == nil {
		t.Fatal("Register() error = nil for duplicate name")
	}
}

func TestReadinessPassesCanceledContextToChecks(t *testing.T) {
	r := health.NewRegistry()
	if err := r.Register("database", func(ctx context.Context) error { return ctx.Err() }); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	report := r.Readiness(ctx)
	if report.Status != health.StatusDown || !errors.Is(report.Checks["database"].Err, context.Canceled) {
		t.Fatalf("unexpected report: %#v", report)
	}
}

func TestRegisterAndReadinessAreRaceFree(t *testing.T) {
	r := health.NewRegistry()
	done := make(chan struct{})
	go func() {
		defer close(done)
		for index := 0; index < 10; index++ {
			name := fmt.Sprintf("check-%d", index)
			if err := r.Register(name, func(context.Context) error { return nil }); err != nil {
				t.Errorf("Register() error = %v", err)
			}
		}
	}()
	for index := 0; index < 10; index++ {
		_ = r.Readiness(context.Background())
	}
	<-done
}
```

- [x] **Step 2: Run tests and verify the package is absent**

Run: `go test ./health -count=1`

Expected: compilation fails because the health API does not exist.

- [x] **Step 3: Implement the concurrency-safe registry**

Create `health/registry.go`:

```go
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
```

- [x] **Step 4: Run cancellation and race coverage**

Run: `go test -race ./health -run 'TestReadinessPassesCanceledContext|TestRegisterAndReadiness' -count=1`

Expected: both tests pass with no race report.

- [x] **Step 5: Verify and commit**

Run:

```bash
go test -race ./health -count=1
go test -race ./...
go vet ./...
```

Expected: all commands exit `0` with no race report.

Commit:

```bash
git add health
git commit -m "feat(health): add readiness registry"
```

---

### Task 6: Foundation Example, Documentation, and CI

**Files:**
- Create: `examples/foundation/main.go`
- Create: `.github/workflows/ci.yml`
- Create: `README.md`
- Modify: every public declaration missing GoDoc in `app`, `apperr`, `config`, `logging`, and `health`

**Interfaces:**
- Consumes: all public APIs produced by Tasks 1 through 5.
- Produces: a compiling explicit-wiring example and automated quality gates used by all later phases.

- [x] **Step 1: Write the compiling foundation example**

Create `examples/foundation/main.go`:

```go
package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/peterydd/tenon/app"
	"github.com/peterydd/tenon/health"
	"github.com/peterydd/tenon/logging"
)

type worker struct {
	logger *slog.Logger
}

func (w *worker) Name() string { return "worker" }
func (w *worker) Start(context.Context) error {
	w.logger.Info("worker started")
	return nil
}
func (w *worker) Stop(context.Context) error {
	w.logger.Info("worker stopped")
	return nil
}

func main() {
	logger, err := logging.New(os.Stdout, logging.Options{Format: logging.FormatJSON})
	if err != nil {
		panic(err)
	}
	checks := health.NewRegistry()
	if err := checks.Register("self", func(context.Context) error { return nil }); err != nil {
		panic(err)
	}
	application := app.New(&worker{logger: logger})
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if err := application.Run(ctx); err != nil {
		logger.Error("application stopped with error", slog.Any("error", err))
		os.Exit(1)
	}
}
```

- [x] **Step 2: Add CI for both supported Go lines**

Create `.github/workflows/ci.yml`:

```yaml
name: ci

on:
  push:
  pull_request:

permissions:
  contents: read

jobs:
  test:
    strategy:
      matrix:
        go: ["1.26.x", "1.27.x"]
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
      - uses: actions/setup-go@v5
        with:
          go-version: ${{ matrix.go }}
          cache: true
      - run: go test -race ./...
      - run: go vet ./...
      - run: go mod tidy
      - run: git diff --exit-code
```

- [x] **Step 3: Write the foundation README**

Create `README.md` with this complete foundation-phase content:

````markdown
# Tenon

Tenon is an opinionated, modular Go framework for building production-ready web APIs.

The current foundation provides explicit application lifecycle management, layered configuration, contextual structured logging, stable application errors, and readiness checks. HTTP, database, authentication, and CLI packages are added in later v0.1 phases.

## Requirements

- Go 1.26 or Go 1.27

## Verify

```bash
go test -race ./...
go vet ./...
```

## Foundation example

```bash
go run ./examples/foundation
```

## Packages

| Package | Responsibility |
|---|---|
| `app` | Ordered startup, runtime monitoring, rollback, and reverse shutdown |
| `apperr` | Stable error codes with safe client details and wrapped causes |
| `config` | Defaults, YAML, environment, and explicit override loading |
| `logging` | Contextual `slog` construction and sensitive-field redaction |
| `health` | Liveness, readiness, dependency checks, and shutdown state |

## Stability

Tenon is pre-v1 software. Public APIs may change between minor releases, and every breaking change will include migration notes.
````

- [x] **Step 4: Add GoDoc and run documentation checks**

Add package comments with these exact sentences before the first `package` clause in one file per package:

```go
// Package app coordinates explicit component startup, runtime monitoring, and shutdown.
// Package apperr defines errors with stable public fields and retained internal causes.
// Package config loads and validates configuration from ordered sources.
// Package logging constructs contextual structured loggers with secret redaction.
// Package health reports process liveness and dependency readiness.
```

Add behavior-focused GoDoc to every exported declaration. Use these sentences as the canonical wording for the main interfaces: `Component participates in application startup and shutdown.`, `Runner performs a component's blocking runtime work.`, `Load merges configured sources into target and validates the decoded value.`, and `Readiness executes registered dependency checks unless shutdown has begun.` Then run:

```bash
go doc ./app
go doc ./apperr
go doc ./config
go doc ./logging
go doc ./health
```

Expected: every command exits `0` and shows the package's public API without missing-package errors.

- [x] **Step 5: Run the complete foundation verification**

Run:

```bash
gofmt -w app apperr config logging health examples
go mod tidy
go test -race ./...
go vet ./...
go build -o /tmp/tenon-foundation ./examples/foundation
```

Start `/tmp/tenon-foundation` with stdout redirected to `/tmp/tenon-foundation.log`, record its PID in `example_pid`, run `kill -TERM "$example_pid"`, and run `wait "$example_pid"`. Then run:

```bash
rg -n 'worker started|worker stopped' /tmp/tenon-foundation.log
```

Expected: the log contains `worker started` before `worker stopped`, and the process exits `0`.

- [x] **Step 6: Inspect the diff and commit the foundation quality gate**

Run:

```bash
git status --short
git diff --check
git diff --stat
```

Expected: only Tenon foundation files are changed; `git diff --check` exits `0`.

Commit:

```bash
git add README.md .github examples app apperr config logging health go.mod go.sum
git commit -m "docs: add foundation example and CI"
```

## Foundation Exit Criteria

The phase is complete only when all statements are true:

- `go test -race ./...` exits `0` on Go 1.26.x and Go 1.27.x.
- `go vet ./...` exits `0` on both supported Go lines.
- Lifecycle tests demonstrate ordered startup, rollback, runtime error propagation, reverse shutdown, joined errors, and stop deadlines.
- Configuration tests demonstrate the exact four-level precedence and double-underscore environment mapping.
- Logging tests demonstrate correlation fields and case-insensitive secret redaction.
- Health tests demonstrate dependency failure, shutdown readiness, liveness, cancellation, duplicates, and concurrent access.
- The example receives a termination signal and exits cleanly.
- Every exported declaration has GoDoc and the README marks pre-v1 API stability accurately.
