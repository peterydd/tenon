# Tenon Database and Migrations Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Add an explicit GORM database lifecycle, transactions, safe error classification, database observability, and Goose SQL migrations for MySQL, PostgreSQL, and CGO-free SQLite.

**Architecture:** `database/gorm` owns a `gorm.Dialector`-injected lifecycle component and exposes the native `*gorm.DB`; `database/migrate` wraps Goose's instance-scoped Provider API and never runs migrations during application startup. Prometheus database statistics remain in `observability/prometheus`, while tracing and slow-query callbacks are installed explicitly by the GORM adapter.

**Tech Stack:** Go 1.26.0+, GORM v1.31.2, GORM MySQL v1.6.0, GORM PostgreSQL v1.6.3, CGO-free `github.com/glebarez/sqlite` v1.11.0, Goose v3.30.1, GORM OpenTelemetry plugin v0.1.16, Prometheus client_golang v1.25.0, Testcontainers-Go v0.45.0.

**Spec:** [Tenon database and migrations design](../specs/2026-11-23-tenon-database-migrations-design.md)

## Global Constraints

- Keep module path `github.com/peterydd/tenon` and the `go 1.26.0` directive; every dependency must compile with Go 1.26.0 and 1.27.x.
- MySQL is the default production database; PostgreSQL is a production-grade option; SQLite is supported for local development, tests, and single-process deployments only.
- The supported SQLite path must compile and test with `CGO_ENABLED=0`.
- Receive a concrete `gorm.Dialector`; do not add a driver-name switch, global registry, dependency injection container, or hidden service locator.
- The official MySQL path uses `mysql.New(mysql.Config{DSN: dsn, SkipInitializeWithVersion: true})`; `New` must not trigger a MySQL network call before `Start`.
- Expose native `*gorm.DB`; do not wrap GORM query methods or use `AutoMigrate`.
- Application startup may check schema state but must never execute `Up`, `Down`, or any other schema mutation.
- Propagate `context.Context` to Ping, transactions, queries, migration operations, logs, and spans.
- Do not automatically retry transactions or migrations.
- Never log or trace DSNs, bound SQL variables, complete SQL statements, native database error text, or migration SQL bodies.
- Prometheus labels are limited to validated logical database name and fixed dialect; never label with host, port, table, SQL, tenant, or error text.
- Use Goose's `NewProvider` API with `WithDisableGlobalRegistry(true)`; never call global `goose.SetDialect`, `goose.SetBaseFS`, or Go migration registration APIs.
- All public APIs require GoDoc. Every behavior change follows red-green-refactor, and every task ends with Race tests plus `go vet ./...`.

## File Map

| File | Responsibility |
|---|---|
| `database/gorm/config.go` | Config validation and dialect-aware pool defaults |
| `database/gorm/options.go` | Logger, tracing, and slow-query functional options |
| `database/gorm/database.go` | GORM construction, `app.Component`, Ping, native handles, and idempotent close |
| `database/gorm/database_test.go` | SQLite lifecycle, validation, pool, and CGO-free contract |
| `database/gorm/transaction.go` | Context-aware transaction callback and rollback behavior |
| `database/gorm/transaction_test.go` | Commit, callback error, cancellation, rollback error, and panic tests |
| `database/gorm/errors.go` | Stable cross-dialect error classification |
| `database/gorm/errors_test.go` | GORM, MySQL, PostgreSQL, and SQLite-code classification tests |
| `database/gorm/tracing.go` | Explicit GORM OpenTelemetry plugin setup, query redaction, and database-span error sanitization |
| `database/gorm/slowlog.go` | Slow-query callback plugin using contextual `slog` |
| `database/gorm/observability_test.go` | Span and slow-log correlation/redaction tests |
| `observability/prometheus/http.go` | Registration hook for extra collectors in the private registry |
| `observability/prometheus/database.go` | `sql.DBStats` Prometheus collector |
| `observability/prometheus/database_test.go` | Metric names, values, labels, and registration tests |
| `database/migrate/runner.go` | Instance-scoped Goose Provider wrapper |
| `database/migrate/status.go` | Stable migration status model |
| `database/migrate/checker.go` | Read-only schema version lifecycle/readiness checker |
| `database/migrate/runner_test.go` | SQLite Up/Down/Status/Version tests |
| `database/migrate/checker_test.go` | Matching, pending, ahead, and metadata-error tests |
| `database/gorm/integration_test.go` | Build-tagged MySQL/PostgreSQL lifecycle and error contracts |
| `database/migrate/integration_test.go` | Build-tagged MySQL/PostgreSQL migration contracts |
| `database/migrate/testdata/integration/*` | Dialect-specific integration migration fixtures |
| `examples/database/server/main.go` | MySQL-default application wiring example |
| `examples/database/migrate/main.go` | Explicit migration command example |
| `examples/database/migrations/embed.go` | Embedded dialect-specific example migration filesystem |
| `examples/database/migrations/*` | MySQL, PostgreSQL, and SQLite example SQL migrations |
| `README.md` | Database support, migration workflow, and example commands |
| `docs/superpowers/plans/2026-11-23-tenon-v0.1-roadmap.md` | Phase 3 completion status after verification and review |

---

### Task 1: GORM Configuration and Lifecycle

**Files:**
- Modify: `go.mod`
- Modify: `go.sum`
- Create: `database/gorm/config.go`
- Create: `database/gorm/options.go`
- Create: `database/gorm/database.go`
- Test: `database/gorm/database_test.go`

**Interfaces:**
- Consumes: `app.Component`, `gorm.Dialector`, `gorm.Config`, `database/sql`, and a caller-owned context.
- Produces: `gormdb.Config`, `gormdb.Option`, `gormdb.New(gorm.Dialector, Config, ...Option) (*Database, error)`, plus `Name`, `Start`, `Stop`, `GORM`, `SQL`, `HealthCheck`, and `Dialect`.

- [ ] **Step 1: Add the pinned runtime dependencies**

Run:

```bash
go get gorm.io/gorm@v1.31.2
go get gorm.io/driver/mysql@v1.6.0
go get gorm.io/driver/postgres@v1.6.3
go get github.com/glebarez/sqlite@v1.11.0
go get github.com/pressly/goose/v3@v3.30.1
go get gorm.io/plugin/opentelemetry@v0.1.16
go mod edit -go=1.26.0
```

Do not add Testcontainers yet; Task 6 owns integration-only dependencies.

- [ ] **Step 2: Write failing lifecycle and configuration tests**

Create `database/gorm/database_test.go` in package `gormdb_test`. Use a temporary file, not `:memory:`, so every SQL connection observes the same SQLite database:

```go
func newSQLiteDialector(t *testing.T) gorm.Dialector {
    t.Helper()
    return sqlite.Open(filepath.Join(t.TempDir(), "tenon.db"))
}

func TestDatabaseLifecycleAppliesSQLiteDefaults(t *testing.T) {
    database, err := gormdb.New(newSQLiteDialector(t), gormdb.Config{Name: "primary"})
    if err != nil {
        t.Fatal(err)
    }
    var _ app.Component = database
    if database.Name() != "database:primary" || database.Dialect() != "sqlite" {
        t.Fatalf("name=%q dialect=%q", database.Name(), database.Dialect())
    }
    if err := database.Start(context.Background()); err != nil {
        t.Fatal(err)
    }
    stats := database.SQL().Stats()
    if stats.MaxOpenConnections != 1 {
        t.Fatalf("MaxOpenConnections = %d", stats.MaxOpenConnections)
    }
    if err := database.HealthCheck(context.Background()); err != nil {
        t.Fatal(err)
    }
    if err := database.Stop(context.Background()); err != nil {
        t.Fatal(err)
    }
    if err := database.Stop(context.Background()); err != nil {
        t.Fatalf("second Stop() = %v", err)
    }
    if err := database.SQL().PingContext(context.Background()); err == nil {
        t.Fatal("PingContext() succeeded after Stop")
    }
}
```

Add table tests that reject nil or unsupported Dialectors, empty/invalid/65-byte names, negative pool/time values, `MaxIdleConns > MaxOpenConns`, and SQLite values other than one for explicitly configured open/idle limits. Add a canceled-context test for `Start` and `HealthCheck`.

Add `TestMySQLConstructionDoesNotConnect`: construct a Dialector with an unreachable loopback DSN using `mysql.New(mysql.Config{DSN: dsn, SkipInitializeWithVersion: true})`, assert `gormdb.New` returns promptly without an error, then assert `Start` fails under a 20-millisecond `PingTimeout`. This locks the official MySQL path to application lifecycle startup instead of Dialector initialization.

- [ ] **Step 3: Verify RED**

Run:

```bash
go test ./database/gorm -run 'TestDatabase|TestConfig' -count=1
```

Expected: compilation fails because `database/gorm` does not exist.

- [ ] **Step 4: Implement configuration normalization**

Create package `gormdb` in `database/gorm/config.go` with the exact public shape:

```go
type Config struct {
    Name               string
    MaxOpenConns       int
    MaxIdleConns       int
    ConnMaxLifetime    time.Duration
    ConnMaxIdleTime    time.Duration
    PingTimeout        time.Duration
    SlowQueryThreshold time.Duration
}

const (
    defaultMaxOpen               = 25
    defaultMaxIdle               = 10
    defaultConnMaxLifetime       = 30 * time.Minute
    defaultConnMaxIdleTime       = 5 * time.Minute
    defaultPingTimeout           = 5 * time.Second
    defaultSlowQueryThreshold    = 200 * time.Millisecond
)
```

Implement `normalizeConfig(cfg Config, dialect string) (Config, error)`. Validate `Name` byte-by-byte against `[A-Za-z0-9._-]`, maximum 64 bytes. Zero values select the table from the spec. For SQLite, normalize open/idle to one and reject explicit values other than one; set connection lifetime and idle time to zero. Return errors that name the invalid field without including DSN data.

Create `database/gorm/options.go` with:

```go
type Option func(*options) error

type options struct{}
```

Task 4 will add concrete observability options without changing `New`.

- [ ] **Step 5: Implement the lifecycle component**

Create `database/gorm/database.go`:

```go
type Database struct {
    name       string
    dialect    string
    gormDB     *gorm.DB
    sqlDB      *sql.DB
    pingTimeout time.Duration
    stopOnce   sync.Once
    stopErr    error
}

func New(dialector gorm.Dialector, cfg Config, optionFns ...Option) (*Database, error)
func (d *Database) Name() string
func (d *Database) Start(ctx context.Context) error
func (d *Database) Stop(context.Context) error
func (d *Database) GORM() *gorm.DB
func (d *Database) SQL() *sql.DB
func (d *Database) HealthCheck(ctx context.Context) error
func (d *Database) Dialect() string
```

Use:

```go
gorm.Open(dialector, &gorm.Config{
    DisableAutomaticPing: true,
    TranslateError:       false,
    Logger:               gormlogger.Discard,
})
```

Reject Dialector names outside `mysql`, `postgres`, and `sqlite`. Apply the normalized pool configuration to `*sql.DB`. `Start` delegates to `HealthCheck`; `HealthCheck` rejects nil context, uses `context.WithTimeout(ctx, pingTimeout)`, and wraps Ping errors. `Stop` closes exactly once. Add compile-time `var _ app.Component = (*Database)(nil)`.

Initialize `resolvedOptions := options{}` and apply every `optionFn` in order inside `New`, rejecting a nil Option instead of calling it. Task 4 will add fields and exported Option constructors without changing this control flow or the `New` signature.

- [ ] **Step 6: Verify lifecycle behavior and CGO-free SQLite**

Run:

```bash
go test -race ./database/gorm -run 'TestDatabase|TestConfig' -count=1
CGO_ENABLED=0 go test ./database/gorm -run TestDatabaseLifecycleAppliesSQLiteDefaults -count=1
go test -race ./... -count=1
go vet ./...
go mod tidy -diff
```

Expected: every command exits zero and `go.mod` still says `go 1.26.0`.

- [ ] **Step 7: Commit**

```bash
git add go.mod go.sum database/gorm
git commit -m "feat(database): add GORM lifecycle"
```

---

### Task 2: Transactions and Stable Error Classification

**Files:**
- Create: `database/gorm/transaction.go`
- Create: `database/gorm/transaction_test.go`
- Create: `database/gorm/errors.go`
- Create: `database/gorm/errors_test.go`

**Interfaces:**
- Consumes: native `*gorm.DB`, `context.Context`, `*sql.TxOptions`, GORM sentinel errors, and unmodified native driver errors.
- Produces: `WithTransaction(context.Context, *gorm.DB, *sql.TxOptions, func(*gorm.DB) error) error`, `ErrorKind`, constants for five stable kinds, and `Classify(error) ErrorKind`.

- [ ] **Step 1: Write failing transaction tests**

Use the Task 1 SQLite helper. Create a table with raw SQL in setup; production code must not call `AutoMigrate`.

```go
func TestWithTransactionCommitsAndRollsBack(t *testing.T) {
    database := startSQLiteDatabase(t)
    if err := database.GORM().Exec(`CREATE TABLE widgets (id INTEGER PRIMARY KEY, name TEXT NOT NULL)`).Error; err != nil {
        t.Fatal(err)
    }
    if err := gormdb.WithTransaction(context.Background(), database.GORM(), nil, func(tx *gorm.DB) error {
        return tx.Exec(`INSERT INTO widgets (id, name) VALUES (1, 'committed')`).Error
    }); err != nil {
        t.Fatal(err)
    }
    sentinel := errors.New("rollback requested")
    err := gormdb.WithTransaction(context.Background(), database.GORM(), nil, func(tx *gorm.DB) error {
        if err := tx.Exec(`INSERT INTO widgets (id, name) VALUES (2, 'rolled-back')`).Error; err != nil {
            return err
        }
        return sentinel
    })
    if !errors.Is(err, sentinel) {
        t.Fatalf("transaction error = %v", err)
    }
    var count int64
    database.GORM().Table("widgets").Count(&count)
    if count != 1 {
        t.Fatalf("row count = %d", count)
    }
}
```

Add tests for nil context, nil DB, nil callback, canceled context, read-only `sql.TxOptions`, callback panic re-propagation after rollback, and rollback error joined with the callback error. For rollback-error injection, use a narrow `database/sql/driver` test double in the test file; do not add production-only hooks.

- [ ] **Step 2: Write failing error-classification tests**

Create literal table cases:

```go
func TestClassify(t *testing.T) {
    cases := []struct {
        name string
        err  error
        want gormdb.ErrorKind
    }{
        {"nil", nil, gormdb.ErrorUnknown},
        {"not found", gorm.ErrRecordNotFound, gormdb.ErrorNotFound},
        {"gorm duplicate", gorm.ErrDuplicatedKey, gormdb.ErrorUniqueViolation},
        {"gorm foreign key", gorm.ErrForeignKeyViolated, gormdb.ErrorForeignKeyViolation},
        {"mysql duplicate", &mysql.MySQLError{Number: 1062}, gormdb.ErrorUniqueViolation},
        {"mysql deadlock", &mysql.MySQLError{Number: 1213}, gormdb.ErrorRetryable},
        {"postgres duplicate", &pgconn.PgError{Code: "23505"}, gormdb.ErrorUniqueViolation},
        {"postgres serialization", &pgconn.PgError{Code: "40001"}, gormdb.ErrorRetryable},
        {"wrapped", fmt.Errorf("repository: %w", gorm.ErrRecordNotFound), gormdb.ErrorNotFound},
        {"unknown", errors.New("syntax error"), gormdb.ErrorUnknown},
    }
    for _, tc := range cases {
        t.Run(tc.name, func(t *testing.T) {
            if got := gormdb.Classify(tc.err); got != tc.want {
                t.Fatalf("Classify() = %q, want %q", got, tc.want)
            }
        })
    }
}
```

Add foreign-key codes MySQL 1451/1452 and PostgreSQL 23503, MySQL retryable 1205/1213, PostgreSQL retryable 40001/40P01, and a test-only error implementing `Code() int` for SQLite base codes 5 (`BUSY`) and 6 (`LOCKED`) plus extended codes 1555 (`PRIMARYKEY`), 2067 (`UNIQUE`), and 787 (`FOREIGNKEY`). Wrap at least one native error and assert both its classification and `errors.Is`/`errors.As` preservation.

- [ ] **Step 3: Verify RED**

Run:

```bash
go test ./database/gorm -run 'TestWithTransaction|TestClassify' -count=1
```

Expected: compilation fails because transaction and classification APIs are absent.

- [ ] **Step 4: Implement the transaction helper**

Implement explicit Begin/Commit/Rollback rather than hiding control flow in a repository wrapper:

```go
func WithTransaction(ctx context.Context, db *gorm.DB, options *sql.TxOptions, fn func(*gorm.DB) error) (result error) {
    if ctx == nil || db == nil || fn == nil {
        return errors.New("transaction context, database, and callback are required")
    }
    tx := db.WithContext(ctx).Begin(options)
    if tx.Error != nil {
        return fmt.Errorf("begin transaction: %w", tx.Error)
    }
    defer func() {
        if recovered := recover(); recovered != nil {
            _ = tx.Rollback().Error
            panic(recovered)
        }
        if result != nil {
            if rollbackErr := tx.Rollback().Error; rollbackErr != nil {
                result = errors.Join(result, fmt.Errorf("rollback transaction: %w", rollbackErr))
            }
        }
    }()
    if err := fn(tx); err != nil {
        return err
    }
    if err := tx.Commit().Error; err != nil {
        return fmt.Errorf("commit transaction: %w", err)
    }
    return nil
}
```

Do not retry and do not convert callback errors into `apperr.Error`.

- [ ] **Step 5: Implement error classification**

Define exact stable values:

```go
type ErrorKind string

const (
    ErrorUnknown             ErrorKind = "unknown"
    ErrorNotFound            ErrorKind = "not_found"
    ErrorUniqueViolation     ErrorKind = "unique_violation"
    ErrorForeignKeyViolation ErrorKind = "foreign_key_violation"
    ErrorRetryable           ErrorKind = "retryable"
)
```

Use `errors.Is` first for GORM sentinel errors, then `errors.As` for `*mysql.MySQLError`, `*pgconn.PgError`, and an internal `interface{ Code() int }`. For SQLite, classify full extended codes 1555 and 2067 as unique violations, 787 as a foreign-key violation, and base `(code & 0xff) == 5 || (code & 0xff) == 6` as retryable. Never match error strings, never replace the supplied error, and do not enable GORM `TranslateError`.

- [ ] **Step 6: Verify and commit**

Run:

```bash
go test -race ./database/gorm -run 'TestWithTransaction|TestClassify' -count=1
go test -race ./... -count=1
go vet ./...
```

Then commit:

```bash
git add database/gorm/transaction.go database/gorm/transaction_test.go database/gorm/errors.go database/gorm/errors_test.go go.mod go.sum
git commit -m "feat(database): add transactions and error classification"
```

---

### Task 3: Prometheus Database Pool Metrics

**Files:**
- Modify: `observability/prometheus/http.go`
- Create: `observability/prometheus/database.go`
- Create: `observability/prometheus/database_test.go`
- Modify: `observability/prometheus/http_test.go`

**Interfaces:**
- Consumes: a validated logical database name, fixed dialect, `*sql.DB`, Prometheus collector APIs, and the existing private registry.
- Produces: `NewDBStatsCollector(name, dialect string, db *sql.DB) (*DBStatsCollector, error)` and `(*HTTPMetrics).Register(...prometheus.Collector) error`.

- [ ] **Step 1: Write failing collector and registration tests**

Open a temporary SQLite database through the public Task 1 API, construct a collector, register it into `HTTPMetrics`, scrape `Handler`, and assert literal names and labels. Keep setup local to this test package:

```go
func TestDBStatsCollectorUsesBoundedLabels(t *testing.T) {
    database, err := gormdb.New(
        sqlite.Open(filepath.Join(t.TempDir(), "metrics.db")),
        gormdb.Config{Name: "primary"},
    )
    if err != nil {
        t.Fatal(err)
    }
    if err := database.Start(context.Background()); err != nil {
        t.Fatal(err)
    }
    t.Cleanup(func() { _ = database.Stop(context.Background()) })
    collector, err := tenonprom.NewDBStatsCollector("primary", "sqlite", database.SQL())
    if err != nil {
        t.Fatal(err)
    }
    metrics, err := tenonprom.NewHTTPMetrics()
    if err != nil {
        t.Fatal(err)
    }
    if err := metrics.Register(collector); err != nil {
        t.Fatal(err)
    }
    recorder := httptest.NewRecorder()
    metrics.Handler().ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/metrics", nil))
    body := recorder.Body.String()
    for _, want := range []string{
        `tenon_database_connections_max{database="primary",dialect="sqlite"} 1`,
        `tenon_database_connections_open{database="primary",dialect="sqlite"}`,
        `tenon_database_connections_in_use{database="primary",dialect="sqlite"}`,
        `tenon_database_connections_idle{database="primary",dialect="sqlite"}`,
        `tenon_database_connection_wait_total{database="primary",dialect="sqlite"}`,
    } {
        if !strings.Contains(body, want) {
            t.Fatalf("missing %q in scrape:\n%s", want, body)
        }
    }
}
```

Add validation cases for nil DB, invalid name, and dialect outside `mysql`, `postgres`, `sqlite`. Register the same collector twice and assert the second call returns an `AlreadyRegisteredError`-wrapped error.

- [ ] **Step 2: Verify RED**

Run:

```bash
go test ./observability/prometheus -run 'TestDBStats|TestHTTPMetricsRegister' -count=1
```

Expected: compilation fails because both APIs are absent.

- [ ] **Step 3: Implement the collector**

Implement `client.Collector` using `client.NewDesc` and `client.MustNewConstMetric`. Export these metrics with only `database` and `dialect` constant labels:

```text
tenon_database_connections_max
tenon_database_connections_open
tenon_database_connections_in_use
tenon_database_connections_idle
tenon_database_connection_wait_total
tenon_database_connection_wait_duration_seconds_total
tenon_database_connections_closed_max_idle_total
tenon_database_connections_closed_max_idle_time_total
tenon_database_connections_closed_max_lifetime_total
```

Read one `sql.DBStats` snapshot per `Collect` call. Validate labels with the same conservative database-name rule as `database/gorm`; keep the validation local rather than introducing a new shared package for two short functions.

- [ ] **Step 4: Add private-registry registration**

Add:

```go
func (m *HTTPMetrics) Register(collectors ...client.Collector) error {
    if m == nil || m.registry == nil {
        return errors.New("Prometheus registry is not initialized")
    }
    for _, collector := range collectors {
        if collector == nil {
            return errors.New("Prometheus collector must not be nil")
        }
        if err := m.registry.Register(collector); err != nil {
            return fmt.Errorf("register Prometheus collector: %w", err)
        }
    }
    return nil
}
```

If a later collector fails, previously registered collectors remain registered; document this non-transactional behavior in GoDoc and test it.

- [ ] **Step 5: Verify and commit**

Run:

```bash
go test -race ./observability/prometheus -count=1
go test -race ./... -count=1
go vet ./...
```

Then commit:

```bash
git add observability/prometheus
git commit -m "feat(observability): add database pool metrics"
```

---

### Task 4: GORM Tracing and Safe Slow-Query Logging

**Files:**
- Modify: `database/gorm/options.go`
- Modify: `database/gorm/database.go`
- Create: `database/gorm/tracing.go`
- Create: `database/gorm/slowlog.go`
- Create: `database/gorm/observability_test.go`

**Interfaces:**
- Consumes: explicit `trace.TracerProvider`, `*slog.Logger`, logging correlation fields, GORM callbacks, and Task 2 `Classify`.
- Produces: `WithLogger(*slog.Logger) Option`, `WithTracerProvider(trace.TracerProvider) Option`, `WithoutSlowQueryLog() Option`, sanitized database spans, and slow-query log records.

- [ ] **Step 1: Write failing tracing tests**

Use `tracetest.NewInMemoryExporter` and an SDK provider. Create a table with raw SQL, clear setup spans, execute a parameterized query containing the literal `private-value`, and force flush:

```go
func TestTracingUsesExplicitProviderAndRedactsQuery(t *testing.T) {
    exporter := tracetest.NewInMemoryExporter()
    provider := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter))
    t.Cleanup(func() { _ = provider.Shutdown(context.Background()) })
    database, err := gormdb.New(
        newSQLiteDialector(t),
        gormdb.Config{Name: "primary"},
        gormdb.WithTracerProvider(provider),
        gormdb.WithoutSlowQueryLog(),
    )
    if err != nil {
        t.Fatal(err)
    }
    startDatabase(t, database)
    exporter.Reset()
    if err := database.GORM().WithContext(context.Background()).Raw(
        `SELECT ? AS secret`, "private-value",
    ).Scan(new(string)).Error; err != nil {
        t.Fatal(err)
    }
    spans := exporter.GetSpans()
    if len(spans) == 0 {
        t.Fatal("no database spans exported")
    }
    encoded := fmt.Sprint(spans)
    if strings.Contains(encoded, "private-value") || strings.Contains(encoded, "SELECT ? AS secret") {
        t.Fatalf("sensitive query data in spans: %s", encoded)
    }
    if !strings.Contains(encoded, "SELECT") {
        t.Fatalf("operation missing from spans: %s", encoded)
    }
}
```

Also set a different global OTel provider and assert it receives no spans. Execute `SELECT * FROM "native-error-secret"`, assert the query returns an error, and assert the exported Span contains neither `native-error-secret` nor the native error text while still carrying error status and `error.type="unknown"`.

- [ ] **Step 2: Write failing slow-query logging tests**

Create a JSON logger backed by `bytes.Buffer`, set `SlowQueryThreshold: time.Nanosecond`, and enrich the query context with `logging.WithRequestID` and `logging.WithTraceID`. Execute an insert with `private-value`; assert one `database query slow` entry contains operation, table, duration, rows, request ID, trace ID, and stable error kind but contains neither SQL nor the private value. Add `WithoutSlowQueryLog` coverage proving no entry is emitted.

- [ ] **Step 3: Verify RED**

Run:

```bash
go test ./database/gorm -run 'TestTracing|TestSlowQuery' -count=1
```

Expected: compilation fails because observability options are absent.

- [ ] **Step 4: Implement explicit tracing**

Extend internal options:

```go
type options struct {
    logger         *slog.Logger
    tracerProvider trace.TracerProvider
    slowQueryLog   bool
}
```

Default `logger` to `slog.Default()` and `slowQueryLog` to true. Each exported Option rejects nil input where applicable.

Install the plugin only when a provider is supplied:

```go
tracing.NewPlugin(
    tracing.WithTracerProvider(provider),
    tracing.WithoutQueryVariables(),
    tracing.WithoutMetrics(),
    tracing.WithoutServerAddress(),
    tracing.WithQueryFormatter(queryOperation),
)
```

Pass a private `safeTracerProvider` wrapper to `tracing.WithTracerProvider`, not the caller's provider directly. Implement wrappers with these responsibilities:

```go
type safeTracerProvider struct{ trace.TracerProvider }
type safeTracer struct{ trace.Tracer }
type safeSpan struct{ trace.Span }

func (p safeTracerProvider) Tracer(name string, opts ...trace.TracerOption) trace.Tracer
func (t safeTracer) Start(ctx context.Context, name string, opts ...trace.SpanStartOption) (context.Context, trace.Span)
func (s safeSpan) RecordError(err error, opts ...trace.EventOption)
func (s safeSpan) SetStatus(code codes.Code, description string)
```

`safeTracer.Start` must replace the original Span in the returned context with `trace.ContextWithSpan(ctx, safeSpan{Span: span})`, because the GORM plugin later retrieves it using `trace.SpanFromContext`. `safeSpan.RecordError` records only `error.type=<Classify(err)>` as an attribute and never forwards the error or its message; `SetStatus` forwards the status code with an empty description. This wrapper is scoped to the GORM plugin and must not mutate global OTel state or sanitize unrelated application spans.

`queryOperation` strips leading whitespace/comments, returns only one of `SELECT`, `INSERT`, `UPDATE`, `DELETE`, `CREATE`, `ALTER`, `DROP`, `PRAGMA`, or `OTHER`, and never returns the rest of the query. If plugin installation fails after the SQL handle is created, close that handle and join close errors before returning.

- [ ] **Step 5: Implement the slow-query callback plugin**

Create a private GORM plugin that registers before/after callbacks for create, query, update, delete, row, and raw operations. The before callback stores `time.Now()` using `tx.InstanceSet`; the after callback reads it and logs only when elapsed meets the threshold:

```go
logging.FromContext(tx.Statement.Context, p.logger).WarnContext(
    tx.Statement.Context,
    "database query slow",
    slog.String("operation", operation),
    slog.String("table", tx.Statement.Table),
    slog.Duration("duration", elapsed),
    slog.Int64("rows", tx.RowsAffected),
    slog.String("error_kind", string(Classify(tx.Error))),
)
```

Never call a GORM logger `fc()` closure and never log `tx.Statement.SQL`, `tx.Statement.Vars`, `tx.Error`, or Dialector DSN fields. Register callbacks with deterministic `tenon:slowlog:*` names and return registration errors.

- [ ] **Step 6: Verify and commit**

Run:

```bash
go test -race ./database/gorm -run 'TestTracing|TestSlowQuery' -count=1
go test -race ./... -count=1
CGO_ENABLED=0 go test ./... -count=1
go vet ./...
```

Then commit:

```bash
git add database/gorm go.mod go.sum
git commit -m "feat(database): add GORM observability"
```

---

### Task 5: Goose Runner and Read-Only Schema Checker

**Files:**
- Create: `database/migrate/runner.go`
- Create: `database/migrate/status.go`
- Create: `database/migrate/checker.go`
- Create: `database/migrate/runner_test.go`
- Create: `database/migrate/checker_test.go`

**Interfaces:**
- Consumes: `*sql.DB`, `fs.FS`, a subdirectory, Goose Provider v3.30.1, and `app.Component`.
- Produces: `Dialect`, `Runner`, `Status`, `NewRunner`, `Up`, `DownOne`, `DownTo`, `Status`, `Version`, `Checker`, `NewChecker`, `Check`, `Name`, `Start`, and `Stop`.

- [ ] **Step 1: Write failing Runner tests using an in-memory migration filesystem**

Use `testing/fstest.MapFS` with a real Goose SQL migration:

```go
func startSQLiteSQL(t *testing.T) *sql.DB {
    t.Helper()
    database, err := gormdb.New(
        sqlite.Open(filepath.Join(t.TempDir(), "migrations.db")),
        gormdb.Config{Name: "migrations"},
    )
    if err != nil {
        t.Fatal(err)
    }
    if err := database.Start(context.Background()); err != nil {
        t.Fatal(err)
    }
    t.Cleanup(func() { _ = database.Stop(context.Background()) })
    return database.SQL()
}

var migrationFS = fstest.MapFS{
    "sqlite/00001_widgets.sql": &fstest.MapFile{Data: []byte(`-- +goose Up
CREATE TABLE widgets (id INTEGER PRIMARY KEY, name TEXT NOT NULL);
-- +goose Down
DROP TABLE widgets;
`)},
}

func TestRunnerUpStatusVersionAndDown(t *testing.T) {
    sqlDB := startSQLiteSQL(t)
    runner, err := migrate.NewRunner(sqlDB, migrate.DialectSQLite, migrationFS, "sqlite")
    if err != nil {
        t.Fatal(err)
    }
    if err := runner.Up(context.Background()); err != nil {
        t.Fatal(err)
    }
    if version, err := runner.Version(context.Background()); err != nil || version != 1 {
        t.Fatalf("Version() = %d, %v", version, err)
    }
    statuses, err := runner.Status(context.Background())
    if err != nil || len(statuses) != 1 || !statuses[0].Applied {
        t.Fatalf("Status() = %#v, %v", statuses, err)
    }
    if err := runner.DownOne(context.Background()); err != nil {
        t.Fatal(err)
    }
    var tableCount int
    if err := sqlDB.QueryRowContext(
        context.Background(),
        `SELECT count(*) FROM sqlite_master WHERE type='table' AND name='widgets'`,
    ).Scan(&tableCount); err != nil {
        t.Fatal(err)
    }
    if tableCount != 0 {
        t.Fatalf("widgets table count = %d", tableCount)
    }
}
```

Add tests for `DownTo(0)`, nil DB, nil FS, empty/escaping directory, unsupported dialect, nil context, negative target version, an empty migration directory, and migrations with missing, duplicate, or reversed Up/Down markers.

- [ ] **Step 2: Write failing Checker tests**

Assert `Check` and `Start` fail while version 1 is pending, pass after `runner.Up`, fail after inserting a synthetic version 999 into `goose_db_version`, and return an error after the SQL handle closes. Assert `Stop` is a no-op and `var _ app.Component = checker` compiles.

- [ ] **Step 3: Verify RED**

Run:

```bash
go test ./database/migrate -run 'TestRunner|TestChecker' -count=1
```

Expected: compilation fails because `database/migrate` does not exist.

- [ ] **Step 4: Implement the instance-scoped Runner**

Define:

```go
type Dialect string

const (
    DialectMySQL    Dialect = "mysql"
    DialectPostgres Dialect = "postgres"
    DialectSQLite   Dialect = "sqlite3"
)

type Runner struct {
    provider *goose.Provider
}

type Status struct {
    Version   int64
    Source    string
    Applied   bool
    AppliedAt time.Time
}
```

In `NewRunner`, validate inputs, call `fs.Sub(migrations, directory)`, map Tenon Dialect constants to Goose constants, then call:

```go
goose.NewProvider(
    gooseDialect,
    db,
    subFS,
    goose.WithDisableGlobalRegistry(true),
)
```

Before constructing the Provider, walk every `.sql` file in the sub-filesystem and require exactly one line whose trimmed content is `-- +goose Up` and one whose trimmed content is `-- +goose Down`, with Up appearing first. Reject an empty SQL migration set and missing, duplicate, or reversed markers during `NewRunner`; ignore non-SQL files and propagate walk/read/scanner errors. This enforces Tenon's reversible-migration contract before Goose's lazy parser runs and prevents `GetVersions` from indexing an empty migration list.

Delegate `Up`, `DownOne`, and `DownTo` to Provider `Up`, `Down`, and `DownTo`; reject nil contexts before delegation, wrap errors with operation context, and discard Provider result details. Map `Provider.Status` exactly as `Version: item.Source.Version`, `Source: item.Source.Path`, `Applied: item.State == goose.StateApplied`, and `AppliedAt: item.AppliedAt`, copying values so Goose types do not become part of the public API. `Version` delegates to `Provider.GetDBVersion`.

- [ ] **Step 5: Implement the Checker**

Define:

```go
type Checker struct {
    runner *Runner
}

func NewChecker(runner *Runner) (*Checker, error)
func (c *Checker) Name() string { return "database-schema" }
func (c *Checker) Start(ctx context.Context) error { return c.Check(ctx) }
func (c *Checker) Stop(context.Context) error { return nil }
func (c *Checker) Check(ctx context.Context) error
```

`Check` calls `provider.GetVersions(ctx)` and `provider.HasPending(ctx)`. Return distinct wrapped errors for current below target, current above target, pending/out-of-order state, and metadata access failure. Do not call any Provider mutation method.

- [ ] **Step 6: Verify and commit**

Run:

```bash
go test -race ./database/migrate -count=1
go test -race ./... -count=1
CGO_ENABLED=0 go test ./... -count=1
go vet ./...
```

Then commit:

```bash
git add database/migrate go.mod go.sum
git commit -m "feat(database): add Goose migrations and schema checks"
```

---

### Task 6: MySQL and PostgreSQL Integration Contracts

**Files:**
- Modify: `go.mod`
- Modify: `go.sum`
- Create: `database/gorm/integration_test.go`
- Create: `database/migrate/integration_test.go`
- Create: `database/migrate/testdata/integration/mysql/00001_contract.sql`
- Create: `database/migrate/testdata/integration/postgres/00001_contract.sql`

**Interfaces:**
- Consumes: Tasks 1-5 public APIs, Docker, Testcontainers MySQL/PostgreSQL modules, MySQL 8.4, and PostgreSQL 17.
- Produces: build-tagged shared contracts proving both production dialects obey the documented lifecycle, transaction, error, migration, and observability behavior.

- [ ] **Step 1: Add pinned integration dependencies**

Run:

```bash
go get github.com/testcontainers/testcontainers-go@v0.45.0
go get github.com/testcontainers/testcontainers-go/modules/mysql@v0.45.0
go get github.com/testcontainers/testcontainers-go/modules/postgres@v0.45.0
go mod edit -go=1.26.0
```

- [ ] **Step 2: Write lifecycle and error contract tests**

Add `//go:build integration`. Start `mysql:8.4` with database `tenon`, user `tenon`, password `tenon`, and `postgres:17-alpine` with equivalent credentials. Obtain DSNs with `ConnectionString`, build `mysql.New(mysql.Config{DSN: dsn, SkipInitializeWithVersion: true})` or `postgres.Open(dsn)`, and run a shared test function.

The shared contract must use raw DDL, not `AutoMigrate`. Pass literal MySQL or PostgreSQL DDL through this test data structure:

```go
type databaseContract struct {
    dialector      gorm.Dialector
    dialect        string
    createParents  string
    createChildren string
}

func runDatabaseContract(t *testing.T, contract databaseContract) {
    exporter := tracetest.NewInMemoryExporter()
    provider := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter))
    t.Cleanup(func() { _ = provider.Shutdown(context.Background()) })
    database, err := gormdb.New(contract.dialector, gormdb.Config{
        Name: "integration",
        MaxOpenConns: 4,
        MaxIdleConns: 2,
    }, gormdb.WithTracerProvider(provider), gormdb.WithoutSlowQueryLog())
    if err != nil {
        t.Fatal(err)
    }
    startDatabase(t, database)
    if database.SQL().Stats().MaxOpenConnections != 4 {
        t.Fatalf("MaxOpenConnections = %d", database.SQL().Stats().MaxOpenConnections)
    }
    for _, statement := range []string{contract.createParents, contract.createChildren} {
        if err := database.GORM().Exec(statement).Error; err != nil {
            t.Fatal(err)
        }
    }
    if err := gormdb.WithTransaction(context.Background(), database.GORM(), nil, func(tx *gorm.DB) error {
        return tx.Exec(`INSERT INTO contract_parents (id, code) VALUES (?, ?)`, 1, "alpha").Error
    }); err != nil {
        t.Fatal(err)
    }
    rollback := errors.New("rollback")
    if err := gormdb.WithTransaction(context.Background(), database.GORM(), nil, func(tx *gorm.DB) error {
        if err := tx.Exec(`INSERT INTO contract_parents (id, code) VALUES (?, ?)`, 2, "beta").Error; err != nil {
            return err
        }
        return rollback
    }); !errors.Is(err, rollback) {
        t.Fatalf("rollback error = %v", err)
    }
    var count int64
    if err := database.GORM().Table("contract_parents").Count(&count).Error; err != nil || count != 1 {
        t.Fatalf("parent count = %d, err = %v", count, err)
    }
    duplicateErr := database.GORM().Exec(
        `INSERT INTO contract_parents (id, code) VALUES (?, ?)`, 3, "alpha",
    ).Error
    if got := gormdb.Classify(duplicateErr); got != gormdb.ErrorUniqueViolation {
        t.Fatalf("duplicate classification = %q, err = %v", got, duplicateErr)
    }
    foreignKeyErr := database.GORM().Exec(
        `INSERT INTO contract_children (id, parent_id) VALUES (?, ?)`, 1, 999,
    ).Error
    if got := gormdb.Classify(foreignKeyErr); got != gormdb.ErrorForeignKeyViolation {
        t.Fatalf("foreign-key classification = %q, err = %v", got, foreignKeyErr)
    }
    var missing struct{ ID int64 }
    notFoundErr := database.GORM().Table("contract_parents").First(&missing, "id = ?", 999).Error
    if got := gormdb.Classify(notFoundErr); got != gormdb.ErrorNotFound {
        t.Fatalf("not-found classification = %q, err = %v", got, notFoundErr)
    }
    spans := exporter.GetSpans()
    if len(spans) == 0 || strings.Contains(fmt.Sprint(spans), "alpha") {
        t.Fatalf("database spans missing or unsafe: %#v", spans)
    }
    collector, err := tenonprom.NewDBStatsCollector("integration", contract.dialect, database.SQL())
    if err != nil {
        t.Fatal(err)
    }
    metrics, err := tenonprom.NewHTTPMetrics()
    if err != nil {
        t.Fatal(err)
    }
    if err := metrics.Register(collector); err != nil {
        t.Fatal(err)
    }
    recorder := httptest.NewRecorder()
    metrics.Handler().ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/metrics", nil))
    wantLabel := `database="integration",dialect="` + contract.dialect + `"`
    if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), wantLabel) {
        t.Fatalf("database metrics code=%d body=%s", recorder.Code, recorder.Body.String())
    }
}
```

Pass the fixed `dialect` label plus `CREATE TABLE contract_parents (id BIGINT PRIMARY KEY, code VARCHAR(64) NOT NULL UNIQUE)` and a matching child table with a foreign key, adding `ENGINE=InnoDB` for MySQL. Enable PostgreSQL foreign keys through its ordinary DDL and ensure MySQL uses InnoDB. After the contract assertions, call `Database.Stop` explicitly, assert a second stop succeeds, and assert `PingContext` fails so closure is tested before cleanup.

Add deterministic retryable tests. For MySQL, insert rows 1 and 2, begin two transactions, have transaction A update row 1 and transaction B update row 2, then concurrently cross-update the other row; assert at least one returned error classifies as `retryable`. For PostgreSQL, begin two `sql.LevelSerializable` transactions, have both read the same counter, update it, then commit both; assert one commit succeeds and the other classifies as `retryable`. Bound every concurrent operation with a five-second context and use channels to enforce lock acquisition order.

- [ ] **Step 3: Write dialect-specific migration fixtures and migration contracts**

Each fixture creates `contract_parents` and `contract_children` with native auto-increment syntax and a foreign key in Up, then drops children before parents in Down. Embed the integration testdata and construct `Runner` with the matching subdirectory.

Assert for both databases: pending Checker failure, `Up`, version 1, matching Checker success, `DownTo(0)`, and absence of both tables.

- [ ] **Step 4: Run integration contracts and resolve only proven dialect gaps**

Run:

```bash
go test -tags=integration ./database/gorm ./database/migrate -count=1
```

If the contracts pass, no production change is required. If they fail, confirm the native error type/code and add a focused failing unit case to `errors_test.go` before changing `Classify`; correct DDL only when the failure is a fixture syntax difference. Do not weaken the shared contract.

- [ ] **Step 5: Verify and commit**

Run:

```bash
go test -tags=integration ./database/gorm ./database/migrate -count=1
go test -race ./... -count=1
CGO_ENABLED=0 go test ./... -count=1
go vet ./...
go mod tidy -diff
```

Then commit:

```bash
git add go.mod go.sum database/gorm/integration_test.go database/migrate/integration_test.go database/migrate/testdata
git commit -m "test(database): add MySQL and PostgreSQL contracts"
```

---

### Task 7: Explicit Migration and Database Server Examples

**Files:**
- Create: `examples/database/migrate/main.go`
- Create: `examples/database/server/main.go`
- Create: `examples/database/migrations/embed.go`
- Create: `examples/database/migrations/mysql/00001_widgets.sql`
- Create: `examples/database/migrations/postgres/00001_widgets.sql`
- Create: `examples/database/migrations/sqlite/00001_widgets.sql`
- Modify: `README.md`

**Interfaces:**
- Consumes: all Phase 3 APIs, existing HTTP/health/metrics/OTel components, environment configuration, and OS signals.
- Produces: a MySQL-default runnable example, an explicit migration command, and documented PostgreSQL/SQLite substitutions.

- [ ] **Step 1: Add dialect-specific example migrations**

Create Goose SQL files that define the same logical `widgets(id, name, created_at)` table using each dialect's native identity and timestamp syntax. Every file includes both `-- +goose Up` and `-- +goose Down`; Down drops `widgets`.

Because Go embed patterns cannot contain `..`, put the embedding declaration beside the three migration directories in `examples/database/migrations/embed.go`:

```go
// Package migrations exposes the example's dialect-specific SQL migrations.
package migrations

import "embed"

// FS contains the MySQL, PostgreSQL, and SQLite migration directories.
//go:embed mysql/*.sql postgres/*.sql sqlite/*.sql
var FS embed.FS
```

- [ ] **Step 2: Implement the explicit migration command**

Embed all three directories and accept exactly these arguments:

```text
go run ./examples/database/migrate up
go run ./examples/database/migrate down
go run ./examples/database/migrate status
go run ./examples/database/migrate version
```

Read `TENON_DATABASE_DIALECT` with default `mysql`, and `TENON_DATABASE_DSN`. Construct the matching Dialector solely in the example switch: MySQL uses `mysql.New(mysql.Config{DSN: dsn, SkipInitializeWithVersion: true})`, PostgreSQL uses `postgres.Open(dsn)`, and SQLite uses `sqlite.Open(dsn)`. Map the same switch to `migrate.DialectMySQL`, `migrate.DialectPostgres`, or `migrate.DialectSQLite` and directory `mysql`, `postgres`, or `sqlite`.

Call `gormdb.New`, then `Database.Start` before passing `Database.SQL()`, the selected migration dialect, `migrations.FS`, and the selected directory to `migrate.NewRunner`. Map `up` to `Runner.Up`, `down` to `Runner.DownOne`, `status` to `Runner.Status`, and `version` to `Runner.Version`; close the database with `Database.Stop` on every path. Reject empty DSN, wrong argument count, and unsupported commands/dialects with exit code 1 and no credential output.

- [ ] **Step 3: Implement the MySQL-default server example**

Wire explicit logger, disabled/local telemetry, `gormdb.Database`, `migrate.Checker`, health registry database and schema checks, DBStats collector registered in existing `HTTPMetrics`, Gin middleware, `/livez`, `/readyz`, `/metrics`, and `GET /widgets/:id` using `database.GORM().WithContext(c.Request.Context())`. Reuse `migrations.FS`; construct the MySQL Dialector with `SkipInitializeWithVersion: true`; register `database.HealthCheck` as `database` and `checker.Check` as `database-schema`.

For a missing widget, call `apperr.Wrap(queryErr, "widget_not_found", http.StatusNotFound, "Widget not found", "The requested widget does not exist")` and pass the result to `gintransport.Abort`. For every other query error, pass the original error to `gintransport.Abort`; the existing `ErrorHandler` returns its fixed `internal_error` problem and never serializes the native cause. Return `{id, name, created_at}` only on success.

Redact HTTP instrumentation error status descriptions as well as database child spans and HTTP responses: otelgin can otherwise serialize original Gin errors into the parent span. Preserve the original Gin error chains, stable error classification/attributes, and request context propagation. Add a recording-provider regression with a sensitive native-error sentinel and verify that no exported span status description, event, or attribute contains it.

Use component order:

```go
app.New(telemetry, database, checker, server, readinessShutdown)
```

The server must fail startup when migrations are pending and must never call `Runner.Up`. Configure Gin trusted proxies exactly as the HTTP example does.

- [ ] **Step 4: Document usage and support boundaries**

Update README package table and add commands for explicit migration before server startup. Document MySQL as default, PostgreSQL as production optional, SQLite as CGO-free local/test/single-process optional, separate migration directories, no `AutoMigrate`, and `CGO_ENABLED=0` verification.

- [ ] **Step 5: Build and run the example against MySQL**

Start a temporary MySQL 8.4 instance, set a DSN, then run:

```bash
go build -o /tmp/tenon-db-migrate ./examples/database/migrate
go build -o /tmp/tenon-db-server ./examples/database/server
TENON_DATABASE_DIALECT=mysql TENON_DATABASE_DSN="$TENON_TEST_MYSQL_DSN" /tmp/tenon-db-migrate up
TENON_DATABASE_DIALECT=mysql TENON_DATABASE_DSN="$TENON_TEST_MYSQL_DSN" TENON_HTTP_ADDR=127.0.0.1:18082 /tmp/tenon-db-server
```

Request `/livez`, `/readyz`, `/metrics`, and `/widgets/1`; assert health and metrics return 200, the missing widget returns the safe application response, then send SIGTERM and assert exit code zero. Run `down` afterward and assert version zero.

- [ ] **Step 6: Verify and commit**

Run:

```bash
go test -race ./... -count=1
CGO_ENABLED=0 go test ./... -count=1
go vet ./...
test -z "$(gofmt -l .)"
go mod tidy -diff
git diff --check
```

Then commit:

```bash
git add examples/database README.md
git commit -m "docs(database): add migration and server examples"
```

---

### Task 8: Phase Verification, Independent Review, and Status

**Files:**
- Modify: `docs/superpowers/plans/2026-11-23-tenon-database-migrations.md`
- Modify: `docs/superpowers/plans/2026-11-23-tenon-v0.1-roadmap.md`
- Modify: files identified by independent review only when the finding is technically verified

**Interfaces:**
- Consumes: the completed Phase 3 branch, Docker, Go 1.26.0 and 1.27.x toolchains, and the design acceptance criteria.
- Produces: fresh verification evidence, independent review with no Critical/Important findings, checked plan steps, and a completed Phase 3 roadmap entry.

- [ ] **Step 1: Run the complete quality gate**

Run from a clean worktree:

```bash
gofmt -w database observability examples
go mod tidy
go mod tidy -diff
go test -race ./... -count=1
CGO_ENABLED=0 go test ./... -count=1
go test -tags=integration ./database/... ./observability/... -count=1
go vet ./...
test -z "$(gofmt -l .)"
git diff --check
GOTOOLCHAIN=go1.26.0 go test ./... -count=1
GOTOOLCHAIN=go1.27.0 go test ./... -count=1
```

- [ ] **Step 2: Verify design requirements directly**

Inspect the code and test outputs to confirm:

```text
No AutoMigrate call exists.
No global goose SetDialect/SetBaseFS/Register call exists.
No GORM tracing plugin falls back to a global provider.
No production GORM configuration enables TranslateError.
No official MySQL example uses mysql.Open or omits SkipInitializeWithVersion.
SQLite tests pass with CGO_ENABLED=0.
Metrics labels are only database and dialect.
Failed database spans expose stable error type/status but no native error message.
Example startup with pending migration fails without modifying schema.
Example startup after explicit migration succeeds and SIGTERM exits cleanly.
```

Use `rg` for forbidden symbols and run the example behavior; source-text scans alone do not replace behavior tests.

- [ ] **Step 3: Request independent code review**

Provide the reviewer the Phase 2 `main` base SHA, Phase 3 head SHA, this plan, and the database design spec. Require findings ordered Critical, Important, Minor with file:line references and a clear ready-to-merge assessment. Fix every verified Critical/Important finding with a new red-green test cycle; record or fix Minor findings based on risk.

- [ ] **Step 4: Re-run the complete quality gate after review fixes**

Repeat every command from Step 1 on the reviewed tree. Do not reuse pre-review results.

- [ ] **Step 5: Mark Phase 3 complete and commit status**

Only after review and verification, check every completed step in this plan and add to the roadmap:

```markdown
状态：已完成（`feat/database-migrations`）
```

Then commit:

```bash
git add docs/superpowers/plans/2026-11-23-tenon-database-migrations.md docs/superpowers/plans/2026-11-23-tenon-v0.1-roadmap.md
git commit -m "docs: complete database and migrations phase"
```

- [ ] **Step 6: Finish the development branch**

Use `superpowers:finishing-a-development-branch`. Re-run the full test suite on the final branch, present local merge / push and PR / keep branch options, and execute only the user's explicit choice.

## Phase Exit Criteria

- MySQL is the documented default and passes real lifecycle, transaction, migration, error, metrics, Trace, and shutdown tests.
- PostgreSQL passes the same production contract.
- SQLite passes default and Race tests with `CGO_ENABLED=0`, using one connection and no cluster/high-concurrency guarantee.
- Native GORM handles remain available and every database operation can receive `context.Context`.
- Transaction callback errors and panic paths roll back; Tenon performs no implicit retries.
- Error classification is stable and retains original errors for Repository handling.
- Goose migrations are explicit, dialect-specific, reversible, and instance-scoped; startup performs only schema checks.
- Logs, metrics, spans, health responses, and HTTP errors reveal no DSN, SQL variables, complete SQL, or sensitive native error details.
- Database metrics share the existing private `/metrics` Registry and use only bounded labels.
- Full Race, CGO-free, Docker integration, Vet, formatting, tidy, Go 1.26.0/1.27.x, example runtime, and independent review gates pass.
