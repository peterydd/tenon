# Task 14 Report: Real MySQL/PostgreSQL Identity Contracts

## Scope

Added the build-tagged shared Identity contract at `examples/identity/integration_test.go` and documented disposable MySQL/PostgreSQL execution in `README.md`. The contract prefers caller-owned external DSNs, falls back to Testcontainers when Docker is reachable, probes Apple `container image ls`, and skips with the exact runtime error when no service is available.

## RED

Before this task there was no Identity integration contract source under `examples/identity`; the tagged target could not exercise a production-dialect workflow. The new contract is intentionally service-gated: without an external DSN or reachable container runtime, each dialect reports a skip instead of passing a false production-coverage result.

## Implemented

- Read-only schema Checker checks missing metadata, accepts the migrated schema, rejects an ahead migration record, and rejects the rolled-back schema.
- MySQL/PostgreSQL migrations are applied and rolled back through the embedded Goose sources; `information_schema` checks native ID/digest types and exact fixed seed IDs, keys, and admin mappings.
- User/status/email uniqueness, role/permission key uniqueness, join primary keys, both join-table foreign keys, Family/user and refresh Family/self-parent foreign keys, refresh digest uniqueness, and refresh parent uniqueness are asserted.
- Bootstrap normalizes email, assigns the fixed admin role, and conflicts without credential reset.
- Login creates independent Families; the live resolver observes role assignment/removal immediately.
- A prepare-callback error leaves the original refresh token usable, while current-session logout revokes only its Family.
- The JSON login response is `no-store`, redacts credentials, and its admin bearer token authorizes the users list against the production database.
- The API checks 401/403 challenge/permission mapping, 429 `Retry-After`, login/refresh/logout `no-store`, refresh/logout flow, disabled/revoked credential rejection, and response redaction.
- The actual server command starts only after the real migration/schema check, serves liveness/readiness/metrics, and exits cleanly after SIGTERM; a host listener denial is reported as an environment skip.
- Invalid role replacement is rejected and the prior role assignment remains unchanged.
- Runtime probes use `exec.CommandContext` with 3-second Docker and 5-second Apple `container` deadlines.
- Server lifecycle subprocess stdout and stderr use separate buffers; diagnostic output is combined only after process exit.
- Concurrent reuse of one refresh token produces one rotation and one replay, revoking the Family while leaving the second Family valid.
- Disabled users become unresolvable, logout-all revokes every administrator Family, and expired Families/children are purged.
- README documents explicit migrate -> bootstrap -> server startup, key rotation, token and RBAC boundaries, external DSNs, Testcontainers, and Apple `container` probing.

## Verification

```text
GOCACHE=$(mktemp -d /tmp/tenon-gocache.XXXXXX) CGO_ENABLED=0 go test ./examples/identity/... -count=1  PASS
GOCACHE=$(mktemp -d /tmp/tenon-gocache.XXXXXX) go test -tags=integration ./examples/identity -run '^$' -count=1  PASS (tagged compile)
GOCACHE=$(mktemp -d /tmp/tenon-gocache.XXXXXX) go test -race -tags=integration ./examples/identity -count=1 -v  PASS (both dialect subtests skipped)
GOCACHE=$(mktemp -d /tmp/tenon-gocache.XXXXXX) go vet ./...  PASS
gofmt -d examples/identity/integration_test.go  CLEAN
git diff --check  CLEAN
```

The race-tagged invocation compiled all server/API/schema assertions, but the actual MySQL/PostgreSQL test bodies and server lifecycle subtest did not run because both dialects were skipped before setup. No assertion from this fix round is represented as runtime-verified against a production database.

The exact runtime limitation was:

```text
container image ls: Error: The operation couldn’t be completed. Operation not permitted
docker: command not found
TENON_TEST_MYSQL_DSN: unset
TENON_TEST_POSTGRES_DSN: unset
```

Therefore this run does not claim MySQL/PostgreSQL execution, nor server/database lifecycle coverage. To obtain GREEN production-dialect evidence, provide disposable external DSNs or start Docker/Apple `container` and rerun `go test -race -tags=integration ./examples/identity -count=1`.

## Self-review

The integration file is build-tagged and imports no SQLite-only dependencies. Database setup and probing commands use bounded contexts. The server lifecycle subtest starts the actual command only after a real database passes migrations and only skips if the host cannot bind a listener; when the database is unavailable, the enclosing dialect subtest skips before reaching it. Unit and CGO-free packages remain external-service-free. No production behavior, plan, or ledger files were modified.
