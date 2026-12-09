# Task 15 Report: Phase Verification and Independent Review

## Independent review

The Phase 4 branch review found no Critical findings. It identified three Important issues and one Minor issue:

- HTTP access logs recorded the raw client IP.
- SQLite application configuration did not enable foreign-key enforcement even though the migration and repository tests enabled it manually.
- Successful logins consumed the per-source failed-login limit.
- PHC parsing split arbitrarily large encoded values before applying the field-level bounds.

All four findings were fixed. Focused regression tests were written first and observed failing, then passed after the changes. The review also identified that refresh concurrency tests serialized through one Repository instance; the MySQL/PostgreSQL integration now sends concurrent refreshes through two independent Repository instances.

## Changes

- Removed `client_ip` from the Gin access log.
- Enabled SQLite foreign keys through the configured DSN, applying to application connections.
- Decremented the source bucket reservation after successful login, leaving the source limit to represent failed attempts.
- Rejected PHC inputs larger than 512 bytes before splitting or decoding.
- Strengthened the MySQL/PostgreSQL refresh replay contract to use separate Repository instances.

## Verification

Passed after the review fixes:

```text
go test -race ./... -count=1
CGO_ENABLED=0 go test ./... -count=1
go vet ./...
go mod tidy -diff
gofmt -l .  (no files listed)
git diff --check
go test -tags=integration ./examples/identity -count=1  (MySQL 8.4 and PostgreSQL 17)
CGO_ENABLED=0 go build -o /tmp/tenon-identity-migrate ./examples/identity/migrate
CGO_ENABLED=0 go build -o /tmp/tenon-identity-bootstrap ./examples/identity/bootstrap
CGO_ENABLED=0 go build -o /tmp/tenon-identity-server ./examples/identity/server
```

The SQLite binary workflow verified server startup fails before migration, migration Up reaches version 1, bootstrap creates the administrator, liveness/readiness and authenticated users/roles endpoints succeed, refresh rotation succeeds, replay returns 401 and invalidates both old and newly issued Access Tokens, SIGTERM shutdown exits zero, and migration Down returns version 0.

The focused log-redaction, limiter, SQLite-foreign-key, and PHC-length regression tests passed. The two disposable database containers were stopped and removed.

## Remaining gates

- The exact Go 1.26.0 and Go 1.27.0 full test suites now pass.
- Task 14 and the four review fixes are committed separately. The final post-commit quality and database gates must still be rerun from a clean worktree before Phase 4 can be marked complete.
- The generated SQLite smoke database, test key files, logs, and three binaries were inspected and removed. Both disposable database containers were stopped and removed.

Review-fix commits: `d0c2551`, `6e48d8a`, `d225139`, `1e603f1`. Task 14 contract commit: `41231b4`.

Phase 4 remains in verification and is not marked complete.
