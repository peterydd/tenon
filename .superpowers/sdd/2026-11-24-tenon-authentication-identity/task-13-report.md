# Task 13 Report: Explicit Identity Commands

## Scope

Added the shared Identity environment loader and the explicit `migrate`, `bootstrap`, and `server` commands. MySQL is the default dialect; PostgreSQL and CGO-free SQLite are selected explicitly. Startup uses the read-only schema checker and never invokes GORM `AutoMigrate`, migration `Up`, or implicit administrator creation.

## RED

The new configuration and command tests were written before implementation. The required first run failed with missing symbols:

```text
CGO_ENABLED=0 GOCACHE=/tmp/tenon-gocache go test ./examples/identity/... -count=1
undefined: Load / ModeServer / run
```

Existing Identity packages continued to pass during this RED run.

## Implemented

- Strict database dialect/DSN selection with safe fixed errors and typed GORM/migration dependencies.
- Strict Ed25519 private/public key decoding, active-key matching through `token.Config`, issuer/audience validation, bounded durations, and HTTP address validation.
- `migrate` accepts exactly `up`, `down`, `status`, or `version` and embeds Identity migrations.
- `bootstrap` checks schema read-only, creates the first administrator through `UserService`, and rejects duplicate email without resetting credentials.
- `server` wires telemetry, database, read-only schema checker, health/readiness, private Prometheus HTTP/auth/database metrics, limiter, repositories, services, authentication middleware, routes, trusted proxy policy, and graceful shutdown.
- Terminal errors omit DSNs, passwords, private/public key material, tokens, and native database text.

## Verification

```text
CGO_ENABLED=0 go test ./examples/identity/... -count=1       PASS
CGO_ENABLED=0 go test -race ./examples/identity/... -count=1 PASS
go vet ./...                                                  PASS
git diff --check                                               PASS
```

The explicit SQLite workflow passed: migration `up`, version `1`, bootstrap, duplicate bootstrap rejection, and migration `down` to version `0`. The pending-schema server test confirmed startup fails before creating tables.

The repository-wide CGO-free sweep is run separately because existing listener tests attempt to bind `127.0.0.1:0`; this sandbox may reject that operation with `operation not permitted`. Such listener failures are environmental rather than Identity command failures.
