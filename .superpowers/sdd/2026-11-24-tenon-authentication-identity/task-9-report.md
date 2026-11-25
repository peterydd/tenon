# Task 9 Report: Transactional Session Repository

## Scope

Implemented the consumer-owned `service.AuthRepository` port, GORM-backed Identity session repository, transactional refresh rotation/replay handling, logout/revocation operations, concrete expired-session cleanup, and live `auth.IdentityResolver`.

`PurgeExpired` remains a concrete repository method and is intentionally excluded from the consumer-owned service port per the SDD ledger ruling.

## TDD Evidence

The initial focused RED run was:

```text
CGO_ENABLED=0 GOCACHE=<temporary> go test ./examples/identity/internal/repository -count=1
...
no non-test Go files in .../examples/identity/internal/repository
FAIL
```

Behavior tests then covered normalized login lookup, password-hash revalidation and upgrade, family/token persistence, successful rotation, concurrent same-token rotation, replay family revocation, callback rollback, live permission resolution, revocation idempotence, and expiration cleanup.

## Verification

```text
CGO_ENABLED=0 GOCACHE=<temporary> go test ./examples/identity/internal/repository -count=1
ok

CGO_ENABLED=0 GOCACHE=<temporary> go test -race ./examples/identity/internal/repository -count=1
ok

CGO_ENABLED=0 GOCACHE=<temporary> go test -race ./examples/identity/internal/service -count=1
ok (no test files)

GOCACHE=<temporary> go vet ./...
ok

git diff --check
ok
```

The repository uses explicit GORM transactions for all state-changing operations, `clause.Locking` for row-locking on production dialects, and a narrow in-process rotation gate to serialize pure-Go SQLite operations. Replay revokes the whole family while allowing the transaction to commit; prepare callback failures roll back token consumption and child creation. Public operation errors expose fixed operation text while retaining causes through `Unwrap`.

## Review Fix Round 1

`Resolve` now uses one joined user/family/RBAC query inside a transaction snapshot, preventing a mixed read across concurrent user disable, family revocation, and role changes. `PurgeExpired` explicitly removes child refresh rows before deleting families, and the SQLite regression test enables foreign keys and verifies the child row is gone.
