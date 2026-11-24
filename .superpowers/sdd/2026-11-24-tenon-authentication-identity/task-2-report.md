# Task 2 Report: Argon2id Password Hashing

## Implementation

- Added `auth/password` with `Config`, `DefaultConfig`, functional options, injectable entropy, Argon2id hashing, strict PHC parsing, verification, and rehash detection.
- Enforced Memory 8-256 MiB (KiB PHC units), Iterations 1-10, Parallelism 1-16, and salt/key lengths 16-64 bytes, including the Argon2 memory/parallelism safety relation.
- Used strict raw Base64 decoding, bounded decimal parsing, constant-time key comparison, and generic parser/entropy errors that do not include password, PHC, salt, or derived-key values.
- Promoted `golang.org/x/crypto v0.58.0` to a direct dependency in `go.mod`; the module already used Go 1.26.

## Files

- `auth/password/config.go`
- `auth/password/options.go`
- `auth/password/hasher.go`
- `auth/password/hasher_test.go`
- `auth/password/fuzz_test.go`
- `go.mod` / `go.sum`

## TDD Evidence

RED: `go test ./auth/password -count=1` failed because `auth/password` had no non-test Go files.

GREEN: `go test ./auth/password -count=1` passed (`ok`, 0.915s before final error-surface tightening).

## Verification

- `go test -race ./auth/password -count=1`: passed.
- `go test ./auth/password -run '^Fuzz' -count=1`: passed.
- `go vet ./...`: passed.
- `go mod tidy -diff`: no diff.
- `git diff --check`: passed.

## Self-review

Reviewed malformed PHC handling, duplicate/missing parameters, algorithm/version rejection, Base64 strictness, configuration boundaries, entropy failure behavior, exact password bytes, unique salts, rehash decisions, and fuzz no-panic behavior. No known concerns remain within this package.

## Review Fixes

- Added `TestRejectsOversizedEncodedFieldsBeforeDecode` covering 87-character raw Base64 salt/key fields.
- Added encoded-length checks before `DecodeString`; only raw Base64 lengths compatible with 16-64 decoded bytes proceed to decoding.
- Added GoDoc for every exported API: `DefaultConfig`, `Option`, `WithRandom`, `Hasher`, `New`, `Hash`, `Verify`, and `NeedsRehash`.

## Review Verification

- `go test ./auth/password -count=1`: `ok   github.com/peterydd/tenon/auth/password 1.866s`
- `go test -race ./auth/password -count=1`: `ok   github.com/peterydd/tenon/auth/password 1.755s`
- `go test ./auth/password -run '^Fuzz' -count=1`: `ok   github.com/peterydd/tenon/auth/password 0.243s`
- `go vet ./...`: passed.
- `go mod tidy -diff`: no diff.
- `git diff --check`: passed.
