# Task 8 Report: Identity Models and Reversible Dialect Migrations

## Implementation

Added seven persistence-only GORM models with explicit table names and no hooks, business logic, or migration calls. Added embedded Goose migrations for MySQL, PostgreSQL, and SQLite with the same dependency-ordered Identity schema, foreign keys, uniqueness/status/digest/parent constraints, lookup and cleanup indexes, fixed catalog seed IDs, and reverse dependency-safe Down sections. Refresh-token family deletion cascades to child refresh tokens for explicit cleanup operations.

## Files Changed

- `examples/identity/internal/model/models.go`
- `examples/identity/migrations/embed.go`
- `examples/identity/migrations/mysql/00001_identity.sql`
- `examples/identity/migrations/postgres/00001_identity.sql`
- `examples/identity/migrations/sqlite/00001_identity.sql`
- `examples/identity/migrations/migrations_test.go`

## TDD RED

Command: `GOCACHE=/tmp/tenon-gocache CGO_ENABLED=0 go test ./examples/identity/migrations -count=1`

Result: expected failure before implementation: `no non-test Go files in .../examples/identity/migrations`.

## TDD GREEN

Command: `GOCACHE=/tmp/tenon-gocache CGO_ENABLED=0 go test ./examples/identity/migrations -count=1`

Result: passed. The SQLite behavior tests verify all seven tables, the fixed admin role and four permission pairs, no seeded users, unique email/role/permission/digest/parent constraints, active/disabled status validation, foreign keys, and `DownTo(0)` schema removal.

## Verification

- `GOCACHE=/tmp/tenon-gocache CGO_ENABLED=0 go test -race ./examples/identity/migrations -count=1`: passed.
- `GOCACHE=/tmp/tenon-gocache go vet ./...`: passed.
- `test -z "$(rg -l 'AutoMigrate' examples/identity --glob '!**/*_test.go' || true)"`: passed; no production `AutoMigrate` references.
- `git diff --check`: passed.
- `gofmt -d` on Go files: clean.

The repository-wide `CGO_ENABLED=0 go test ./... -count=1` run reaches existing `transport/gin` listener tests that attempt to bind `127.0.0.1:0`; this sandbox denies that socket operation. The failure is outside Task 8 and the scoped migration tests pass independently.

## Self-Review

Migration SQL uses native dialect storage types (`CHAR(36)`/`BINARY(32)`, `VARCHAR(36)`/`BYTEA`, and `TEXT`/`BLOB`), explicit foreign-key relationships, cleanup indexes, and fixed catalog IDs shared across dialects. Models remain persistence-only and use nullable pointers for revocation, use, and parent timestamps/relationships. No known Task 8 correctness concerns remain.
