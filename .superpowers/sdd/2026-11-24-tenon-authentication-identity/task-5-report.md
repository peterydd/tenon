# Task 5 Report: Bounded Single-Process Login Limiter

## Implementation

- Added `auth/limit.Config`, defaults, validation, `Option`, and `WithClock`.
- Added mutex-protected `auth/limit.Memory`, implementing `auth.AttemptLimiter`.
- Uses SHA-256 keys with separate `combination` and `source` domains; email and source plaintext are never stored in map keys.
- `Allow` expires old buckets, checks capacity and both limits, then increments both counters atomically. Blocked attempts do not increment.
- `Success` deletes only the combination bucket. The map is bounded and fails closed when a new attempt would exceed `MaxEntries`; no cleanup goroutine is started.
- Added tests for thresholds, source limits, success behavior, expiry, validation, cancellation, hashing, capacity, and concurrent access.

## Verification Evidence

- RED: `GOCACHE=/tmp/tenon-gocache go test ./auth/limit -count=1` initially failed to compile because `Config`, `Memory`, `NewMemory`, and `WithClock` were undefined.
- GREEN/race: `GOCACHE=/tmp/tenon-gocache go test -race ./auth/limit -count=1` passed (`ok`, 1.581s).
- Vet: `GOCACHE=/tmp/tenon-gocache go vet ./...` passed with no diagnostics.
- Formatting: `git diff --check` passed with no diagnostics.

## Concerns

The implementation is intentionally single-process and fixed-window. Distributed deployments must inject another `auth.AttemptLimiter` implementation. Capacity is measured in hashed bucket entries, so one new attempt may require two entries.

## Review Fixes

- Captured the injected clock after acquiring the limiter mutex, so expiry, limit checks, retry calculation, and increments use one linearized timestamp.
- Split source-limit coverage into an isolated exact 50-email case and asserted that the 51st and repeated blocked attempts remain blocked.
- Added bounded email/source input validation before hashing to prevent allocations proportional to attacker-controlled input; oversized attempts return an error without changing map size.

## Review Fix Verification

- `GOCACHE=/tmp/tenon-gocache go test -race ./auth/limit -count=1` passed (`ok`, 1.516s).
- `GOCACHE=/tmp/tenon-gocache go vet ./...` passed with no diagnostics.
- `git diff --check` passed with no diagnostics.
