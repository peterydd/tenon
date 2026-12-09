# Tenon

Tenon is an opinionated, modular Go framework for building production-ready web APIs.

Tenon currently provides explicit application lifecycle management, layered configuration, contextual structured logging, stable application errors, Gin HTTP transport, health endpoints, Prometheus metrics, OpenTelemetry tracing, GORM database lifecycle, and explicit SQL migrations. Authentication and CLI packages are added in later v0.1 phases.

## Requirements

- Go 1.26 or Go 1.27

## Verify

```bash
go test -race ./... -count=1
CGO_ENABLED=0 go test ./... -count=1
go vet ./...
```

## Foundation example

```bash
go run ./examples/foundation
```

## HTTP and observability example

```bash
TENON_HTTP_ADDR=127.0.0.1:8080 go run ./examples/http
curl http://127.0.0.1:8080/hello
curl http://127.0.0.1:8080/livez
curl http://127.0.0.1:8080/readyz
curl http://127.0.0.1:8080/metrics
```

The example keeps OTLP export disabled while retaining explicit trace instrumentation. Production applications enable `observability/otel.Config` and provide an OTLP endpoint or the standard OpenTelemetry environment variables.

## Database and explicit migrations example

MySQL is the default production database. PostgreSQL is a production-supported alternative. SQLite uses the CGO-free `github.com/glebarez/sqlite` driver and is supported for local development, tests, and single-process deployments. SQLite is not intended for multiple processes sharing a file, clustered deployments, network filesystems, or high write concurrency; Tenon uses a single connection for SQLite.

Create an empty database and supply credentials through the environment. For MySQL, include `parseTime=true` so GORM can read timestamps:

```bash
export TENON_DATABASE_DIALECT=mysql # also the default when unset
export TENON_DATABASE_DSN='user:password@tcp(127.0.0.1:3306)/tenon?parseTime=true&loc=UTC'
go run ./examples/database/migrate up
go run ./examples/database/migrate status
go run ./examples/database/migrate version
TENON_HTTP_ADDR=127.0.0.1:18082 go run ./examples/database/server
```

In another terminal:

```bash
curl http://127.0.0.1:18082/livez
curl http://127.0.0.1:18082/readyz
curl http://127.0.0.1:18082/metrics
curl http://127.0.0.1:18082/widgets/1
```

The migration creates an empty `widgets(id, name, created_at)` table. A missing widget returns a safe `widget_not_found` 404 problem. Other query failures return the fixed `internal_error` 500 problem without SQL or native driver details. Health and metrics include database connectivity, schema readiness, and connection pool statistics. Telemetry export is disabled for this local example; tracing remains explicitly wired. Send SIGINT or SIGTERM to stop gracefully.

Migrations are a separate deployment step. Server startup only checks the schema and refuses to start when migrations are pending, ahead of the binary, or missing metadata. It never runs migrations or GORM `AutoMigrate`. Use reviewed SQL migrations in production and run the migration command from a single deployment job. After stopping the server, roll back the latest migration explicitly:

```bash
go run ./examples/database/migrate down
go run ./examples/database/migrate version # 0 after rolling back this example's only migration
```

`status` prints JSON migration records; `version` prints the numeric version. The migration command accepts exactly one of `up`, `down`, `status`, or `version`; invalid input exits with code 1.

Both binaries select the driver and matching embedded migration directory explicitly. The directories `examples/database/migrations/mysql`, `postgres`, and `sqlite` contain separate, reversible Goose SQL files using native identity and timestamp types. Keep their logical schema changes aligned; SQL is not assumed portable between engines.

To use PostgreSQL, set these variables before running the same migration and server commands:

```bash
export TENON_DATABASE_DIALECT=postgres
export TENON_DATABASE_DSN='host=127.0.0.1 port=5432 user=tenon password=password dbname=tenon sslmode=disable'
```

The PostgreSQL DSN above is for a local instance; configure TLS for production. For a local SQLite file:

```bash
export TENON_DATABASE_DIALECT=sqlite
export TENON_DATABASE_DSN=/tmp/tenon-widgets.db
CGO_ENABLED=0 go run ./examples/database/migrate up
CGO_ENABLED=0 TENON_HTTP_ADDR=127.0.0.1:18082 go run ./examples/database/server
```

The example switches use `mysql.New(mysql.Config{DSN: dsn, SkipInitializeWithVersion: true})`, `postgres.Open(dsn)`, or `sqlite.Open(dsn)`. Driver selection stays in application code; the framework receives an explicit Dialector. Keep SQLite migration and server processes sequential.

Build and verify without CGO:

```bash
CGO_ENABLED=0 go build -o /tmp/tenon-db-migrate ./examples/database/migrate
CGO_ENABLED=0 go build -o /tmp/tenon-db-server ./examples/database/server
CGO_ENABLED=0 go test ./... -count=1
```

Real MySQL and PostgreSQL integration tests use Testcontainers and Docker by default:

```bash
go test -tags=integration ./database/... ./observability/...
```

An existing database can be used instead, including instances started with Apple `container`. Set one or both external DSNs; unset dialects continue to use Testcontainers:

```bash
export TENON_TEST_MYSQL_DSN='tenon:password@tcp(127.0.0.1:13306)/tenon?parseTime=true&loc=UTC'
export TENON_TEST_POSTGRES_DSN='host=127.0.0.1 port=15432 user=tenon password=password dbname=tenon sslmode=disable'
go test -tags=integration ./database/gorm -count=1
```

The GORM integration suite leaves its contract tables behind for inspection. The migration integration suite drops only `contract_children`, `contract_parents`, and `goose_db_version` before each dialect run; unrelated tables are left untouched. External DSNs must point to disposable databases because these suites create and drop schema objects. Run:

```bash
go test -tags=integration ./database/migrate ./observability/... -count=1
```

External credentials remain caller-owned and are never printed by Tenon. Use disposable databases only.

## Identity example

The Identity reference application uses the same explicit migration lifecycle, with MySQL as the default production dialect and PostgreSQL as a supported alternative. SQLite remains CGO-free and is intended for local, test, and single-process use only. Run the commands in this order against an empty database:

```bash
export TENON_DATABASE_DIALECT=mysql
export TENON_DATABASE_DSN='tenon:password@tcp(127.0.0.1:3306)/tenon?parseTime=true&loc=UTC'
go run ./examples/identity/migrate up
export TENON_BOOTSTRAP_ADMIN_EMAIL='admin@example.test'
export TENON_BOOTSTRAP_ADMIN_PASSWORD='replace-with-a-12-byte-minimum-password'
go run ./examples/identity/bootstrap
go run ./examples/identity/server
```

`server` performs only a read-only schema check. It never runs migrations, creates users, or resets bootstrap credentials. `bootstrap` requires the schema to be current and conflicts when the normalized email already exists. Use `go run ./examples/identity/migrate status|version|down` for explicit migration operations.

Access Tokens default to 15 minutes and Refresh Families to an absolute 30 days. Clients own token storage; the example intentionally provides no Cookie sessions or CSRF/browser flow. Authorization is live: each protected request resolves current user status, session Family status, roles, and permissions. Logout revokes one Family; logout-all and disabling a user revoke all Families; reusing a rotated Refresh Token revokes its Family. The catalog contains only the fixed `admin` role and `users.read`, `users.write`, `roles.read`, and `permissions.read` permissions. There is no public registration or password-recovery flow. The built-in limiter is bounded and single-process; clustered deployments must inject a distributed `auth.AttemptLimiter`.

Generate an Ed25519 key pair outside the application, then provide strict standard-Base64 private-key bytes and a JSON map of trusted public-key bytes. The active `kid` must be present in the public-key map; rotation is additive: publish the new public key, switch `TENON_AUTH_ACTIVE_KID`, then remove the old key only after its Access Tokens expire.

Identity production-dialect contracts use disposable MySQL 8.4 and PostgreSQL 17 services. External DSNs must point to disposable databases. They are never reset unless `TENON_TEST_RESET_DB=1`; with opt-in, the suite drops only the Identity tables and `goose_db_version` before migration, leaving unrelated tables untouched:

```bash
export TENON_TEST_MYSQL_DSN='tenon:password@tcp(127.0.0.1:13306)/tenon?parseTime=true&loc=UTC'
export TENON_TEST_POSTGRES_DSN='host=127.0.0.1 port=15432 user=tenon password=password dbname=tenon sslmode=disable'
export TENON_TEST_RESET_DB=1
go test -tags=integration ./examples/identity -count=1
go test -race -tags=integration ./examples/identity -count=1
```

Without external DSNs the suite uses Testcontainers when Docker is reachable. On macOS, `container image ls` is the runtime probe for Apple `container`; start its container system first and export DSNs for the resulting ports. If neither service is available, the build-tagged tests skip with the exact runtime error; they do not claim MySQL/PostgreSQL coverage.

## Packages

| Package | Responsibility |
|---|---|
| `app` | Ordered startup, runtime monitoring, rollback, and reverse shutdown |
| `apperr` | Stable error codes with safe client details and wrapped causes |
| `config` | Defaults, YAML, environment, and explicit override loading |
| `logging` | Contextual `slog` construction and sensitive-field redaction |
| `health` | Liveness, readiness, dependency checks, and shutdown state |
| `transport/gin` | Gin server lifecycle, safe errors, middleware, health and observability adapters |
| `database/gorm` | Explicit GORM lifecycle, pools, transactions, error classification and safe query observability |
| `database/migrate` | Explicit reversible SQL migrations and read-only schema startup/readiness checks |
| `observability/prometheus` | Private Prometheus registry, bounded-label HTTP metrics and database pool statistics |
| `observability/otel` | Explicit OpenTelemetry SDK, OTLP exporter and W3C propagation lifecycle |

## Stability

Tenon is pre-v1 software. Public APIs may change between minor releases, and every breaking change will include migration notes.
