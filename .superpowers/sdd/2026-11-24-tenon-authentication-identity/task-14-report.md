# Task 14 Report: Real MySQL/PostgreSQL Identity Contracts

## Scope

Added the build-tagged shared Identity contract at `examples/identity/integration_test.go` and documented disposable MySQL/PostgreSQL execution in `README.md`. The contract prefers caller-owned external DSNs only with `TENON_TEST_RESET_DB=1`, falls back to fresh Testcontainers when Docker is reachable, probes Apple `container image ls`, and skips with the exact runtime error when no service is available.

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
- Server lifecycle requests drain their response bodies before closing them, so the shutdown assertion tests graceful server exit without leaving unread client responses.
- Permission seed queries use the non-reserved `permission_key` alias, and constraint fixtures run after fixed-catalog/service assertions to avoid contaminating catalog counts.
- Repeated runs reset only `refresh_tokens`, `token_families`, `role_permissions`, `user_roles`, `permissions`, `roles`, `users`, and `goose_db_version`; external DSNs require explicit `TENON_TEST_RESET_DB=1` opt-in and disposable databases.
- Concurrent reuse of one refresh token through two independent Repository instances produces one rotation and one replay, revoking the Family while leaving the second Family valid.
- Disabled users become unresolvable, logout-all revokes every administrator Family, and expired Families/children are purged.
- README documents explicit migrate -> bootstrap -> server startup, key rotation, token and RBAC boundaries, external DSNs, Testcontainers, and Apple `container` probing.

## Verification

```text
CGO_ENABLED=0 go test ./examples/identity/... -count=1  PASS
go test -tags=integration ./examples/identity -count=1  PASS (MySQL 8.4 and PostgreSQL 17)
go test -race -tags=integration ./examples/identity -count=1  PASS (MySQL 8.4 and PostgreSQL 17)
go test -tags=integration ./database/migrate -count=2  PASS (MySQL 8.4 and PostgreSQL 17)
go test -race ./... -count=1  PASS
CGO_ENABLED=0 go test ./... -count=1  PASS
go vet ./...  PASS
go mod tidy -diff  PASS
test -z "$(gofmt -l .)"  PASS
git diff --check  PASS
```

The production-dialect contracts ran against fresh, dedicated Apple Container instances (`mysql:8.4` and `postgres:17`) with empty `tenon` databases and `TENON_TEST_RESET_DB=1`. MySQL's actual server lifecycle initially showed an intermittent HTTP shutdown deadline. The cause was the contract closing response bodies without reading them; after draining each lifecycle response, the MySQL contract passed three consecutive runs with the original redacted server error path. The full MySQL/PostgreSQL contract then passed in both standard and race modes. No production server error handling was changed.

The temporary database instances were created specifically for this run and contained no user data. Credentials and DSNs are intentionally omitted from this report.

## Post-review verification

The Task 15 review added a two-Repository-instance refresh race to the shared MySQL/PostgreSQL contract. After the review fixes, the complete integration contract passed against disposable MySQL 8.4 and PostgreSQL 17 containers. Both containers were stopped and removed after the run.

## Self-review

The integration file is build-tagged and imports no SQLite-only dependencies. Database setup and probing commands use bounded contexts. The server lifecycle subtest starts the actual command only after a real database passes migrations and only skips if the host cannot bind a listener; when the database is unavailable, the enclosing dialect subtest skips before reaching it. Unit and CGO-free packages remain external-service-free.
