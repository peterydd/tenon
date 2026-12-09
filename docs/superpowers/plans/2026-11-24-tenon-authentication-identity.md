# Tenon Authentication and Identity Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Add reusable password, Access Token, Refresh Token, identity-context, authorization, and login-limiting primitives plus a runnable MySQL-default Identity reference module with PostgreSQL and CGO-free SQLite support.

**Architecture:** Public `auth` packages remain independent of Gin, GORM, and the reference user schema. `transport/gin` adapts strict bearer verification and live `IdentityResolver` lookups into request context, while `examples/identity/internal` owns replaceable GORM repositories, services, HTTP handlers, and dialect-specific migrations.

**Tech Stack:** Go 1.26.0+, `golang.org/x/crypto` v0.58.0, `github.com/golang-jwt/jwt/v5` v5.3.1, `github.com/google/uuid` v1.6.0, Gin v1.12.0, GORM v1.31.2, Goose v3.30.1, Prometheus client_golang v1.25.0, OpenTelemetry v1.47.0, Testcontainers-Go v0.45.0.

**Spec:** [Tenon authentication and Identity design](../specs/2026-11-24-tenon-authentication-identity-design.md)

## Global Constraints

- Keep module path `github.com/peterydd/tenon` and the `go 1.26.0` directive; support exact Go 1.26.0 and Go 1.27.x.
- Use `golang.org/x/crypto/argon2`, `github.com/golang-jwt/jwt/v5`, standard-library Ed25519/SHA-256/`crypto/rand`, and `github.com/google/uuid`; do not implement cryptographic algorithms or JWT encoding.
- The default identity is normalized email plus password; do not add public registration, email verification, password recovery, Cookie sessions, CSRF, OAuth/OIDC, MFA, API keys, or browser UI.
- Access Tokens use only Ed25519 `EdDSA` and contain `iss`, `aud`, `sub`, `sid`, `jti`, `iat`, `nbf`, and `exp`; they never contain email, status, roles, or permissions.
- Password defaults are Argon2id v19 with 64 MiB memory, three iterations, parallelism two, 16-byte salt, and 32-byte key; accepted PHC resource bounds must match the spec.
- Access Token TTL defaults to 15 minutes; Refresh Token Family lifetime defaults to an absolute 30 days and never slides.
- Refresh Tokens contain 32 random bytes encoded as 43-character unpadded Base64URL; persist only their 32-byte SHA-256 digest.
- Every refresh rotates the token. Reuse of an already-used token commits revocation of that Family before returning a safe error, including concurrent reuse.
- A replayed Family must not revoke another Family belonging to the same user.
- Resolve current user status, Family status, and permissions on every protected request; do not cache authorization state globally or embed permissions in JWTs.
- RBAC is strictly user -> role -> permission, with no role inheritance, direct user permissions, wildcards, ABAC, or implicit administrator bypass.
- All IDs are application-generated UUIDv7 values stored as canonical 36-character strings across MySQL, PostgreSQL, and SQLite.
- MySQL is the default production example; PostgreSQL is a production option; pure-Go SQLite is local/test/single-process only and must pass with `CGO_ENABLED=0`.
- Services never call `AutoMigrate`; explicit Goose migrations initialize schema and the fixed role/permission catalog, while startup only uses the read-only schema Checker.
- The built-in limiter is bounded and single-process only; multi-instance deployments inject a distributed `auth.AttemptLimiter` implementation.
- Never expose or record passwords, PHC strings, JWTs, Refresh Tokens, token digests, private/public key material, email-existence signals, native database errors, or full authorization headers.
- Prometheus labels come only from fixed operation/outcome allowlists; never label with users, emails, sessions, permissions, source addresses, Token IDs, or error text.
- All public APIs require GoDoc. Every behavior follows RED -> GREEN -> refactor, every task ends with focused Race tests and `go vet ./...`, and every independently reviewable task receives its own commit.

## File Map

| File | Responsibility |
|---|---|
| `auth/credential.go` | Immutable verified Access credential and verifier interface |
| `auth/identity.go` | Immutable request Identity, resolver interface, context helpers, and permission validation |
| `auth/limiter.go` | Login attempt and limiter contract |
| `auth/recorder.go` | Bounded authentication/authorization observation contract and no-op implementation |
| `auth/password/config.go` | Argon2id defaults, hard resource bounds, and options |
| `auth/password/hasher.go` | PHC encode, parse, hash, verify, and rehash detection |
| `auth/password/*_test.go` | Password behavior and malicious-input seed/fuzz coverage |
| `auth/token/config.go` | Ed25519 key-set, issuer, audience, TTL, leeway, and option validation |
| `auth/token/manager.go` | Strict JWT issue and verify behavior |
| `auth/token/*_test.go` | Claims, algorithm, key rotation, time, redaction, and fuzz coverage |
| `auth/refresh/refresh.go` | High-entropy token generation, canonical parsing, and digesting |
| `auth/refresh/*_test.go` | Entropy failure, canonical encoding, digest, and fuzz coverage |
| `auth/limit/memory.go` | Bounded concurrent single-process login limiter |
| `auth/limit/memory_test.go` | Threshold, expiry, capacity, source-wide, success, and Race contracts |
| `transport/gin/authentication.go` | Strict Bearer authentication, live identity resolution, and authorization middleware |
| `transport/gin/authentication_test.go` | 401/403 headers, context propagation, permission, metrics, and leak tests |
| `observability/prometheus/auth.go` | Fixed-label auth and authorization counters |
| `observability/prometheus/auth_test.go` | Metric names, allowlists, values, and private-registry registration |
| `examples/identity/migrations/embed.go` | Embedded Identity migrations for all dialects |
| `examples/identity/migrations/{mysql,postgres,sqlite}/00001_identity.sql` | Reversible schema plus fixed role/permission seed data |
| `examples/identity/internal/model/models.go` | GORM persistence models and table names only; no migration behavior |
| `examples/identity/internal/service/auth_repository.go` | Authentication repository port and rotation result types |
| `examples/identity/internal/repository/auth.go` | Login session, refresh rotation, revocation, and resolver persistence |
| `examples/identity/internal/repository/auth_test.go` | SQLite transaction, replay, revocation, and resolver contracts |
| `examples/identity/internal/service/auth.go` | Login, refresh, logout, password upgrade, safe errors, audit, and traces |
| `examples/identity/internal/service/auth_test.go` | Authentication business rules with fakes and deterministic clock/IDs |
| `examples/identity/internal/service/users.go` | User and RBAC DTOs, repository port, validation, and business rules |
| `examples/identity/internal/repository/users.go` | User/RBAC persistence, disable-and-revoke transaction, and pagination |
| `examples/identity/internal/{repository,service}/users_test.go` | User creation, conflicts, role replacement, listing, and disable contracts |
| `examples/identity/internal/http/handler.go` | Strict JSON decoding and auth/user response encoding |
| `examples/identity/internal/http/routes.go` | `/v1` route and permission composition |
| `examples/identity/internal/http/http_test.go` | Full JSON API, safe errors, headers, pagination, and RBAC behavior |
| `examples/identity/internal/appconfig/config.go` | Safe database, Ed25519, TTL, and example environment parsing |
| `examples/identity/migrate/main.go` | Explicit Identity migration command |
| `examples/identity/bootstrap/main.go` | Explicit initial administrator command |
| `examples/identity/server/main.go` | MySQL-default runnable application wiring |
| `examples/identity/*/main_test.go` | Command validation, redaction, SQLite workflow, readiness, and shutdown |
| `examples/identity/integration_test.go` | Build-tagged MySQL/PostgreSQL migration and Identity behavior contracts |
| `README.md` | Identity configuration, explicit migrate/bootstrap/run flow, key rotation, and support boundaries |
| `docs/superpowers/plans/2026-11-23-tenon-v0.1-roadmap.md` | Phase 4 status after all gates and review pass |

---

### Task 1: Core Credential, Identity, Limiter, and Recorder Contracts

**Files:**
- Create: `auth/credential.go`
- Create: `auth/identity.go`
- Create: `auth/limiter.go`
- Create: `auth/recorder.go`
- Test: `auth/identity_test.go`

**Interfaces:**
- Consumes: `context.Context`, stable UUID strings produced by later tasks, and exact permission strings.
- Produces: `auth.Credential`, `auth.AccessVerifier`, `auth.Identity`, `auth.IdentityResolver`, `auth.LoginAttempt`, `auth.AttemptLimiter`, `auth.Recorder`, `auth.NopRecorder`, `WithIdentity`, and `IdentityFromContext`.

- [x] **Step 1: Write failing immutable identity and contract tests**

Create external-package tests that require constructor validation, copied permission input/output, exact matching, independent contexts, and compilable fakes:

```go
func TestIdentityCopiesAndMatchesPermissions(t *testing.T) {
    input := []string{"users.write", "users.read", "users.read"}
    identity, err := auth.NewIdentity("019b14d8-0000-7000-8000-000000000010", "019b14d8-0000-7000-8000-000000000011", input)
    if err != nil { t.Fatal(err) }
    input[0] = "changed"
    if !identity.HasPermission("users.read") || !identity.HasPermission("users.write") || identity.HasPermission("users") {
        t.Fatalf("permission set changed or matched inexactly: %v", identity.Permissions())
    }
    got := identity.Permissions()
    got[0] = "changed-again"
    if identity.HasPermission("changed-again") { t.Fatal("Permissions exposed mutable storage") }
}

func TestIdentityContextIsExplicit(t *testing.T) {
    identity, _ := auth.NewIdentity("user", "session", []string{"users.read"})
    if _, ok := auth.IdentityFromContext(context.Background()); ok { t.Fatal("empty context contained identity") }
    ctx := auth.WithIdentity(context.Background(), identity)
    if got, ok := auth.IdentityFromContext(ctx); !ok || got != identity { t.Fatalf("identity=%v ok=%v", got, ok) }
}
```

Add cases rejecting nil contexts/identities, empty subject/session, invalid permissions, a permission longer than 128 bytes, and nil interface implementations. Compile fakes for every interface and assert `NopRecorder` accepts the fixed calls without panicking.

- [x] **Step 2: Verify RED**

Run: `go test ./auth -count=1`

Expected: compilation fails because package `auth` does not exist.

- [x] **Step 3: Implement the exact public contracts**

Use private fields and copy all slices:

```go
type Credential struct {
    subjectID string
    sessionID string
    tokenID   string
    issuedAt  time.Time
    expiresAt time.Time
}

func NewCredential(subjectID, sessionID, tokenID string, issuedAt, expiresAt time.Time) (Credential, error)
func (c Credential) SubjectID() string
func (c Credential) SessionID() string
func (c Credential) TokenID() string
func (c Credential) IssuedAt() time.Time
func (c Credential) ExpiresAt() time.Time

type AccessVerifier interface {
    Verify(context.Context, string) (Credential, error)
}

type IdentityResolver interface {
    Resolve(context.Context, string, string) (*Identity, error)
}

func NewIdentity(subjectID, sessionID string, permissions []string) (*Identity, error)
func (i *Identity) SubjectID() string
func (i *Identity) SessionID() string
func (i *Identity) Permissions() []string
func (i *Identity) HasPermission(string) bool
func WithIdentity(context.Context, *Identity) context.Context
func IdentityFromContext(context.Context) (*Identity, bool)
```

Permission strings contain 1 to 128 ASCII bytes and match dot-separated lowercase segments whose characters are `[a-z0-9_]`; require at least one dot. Sort and deduplicate once in `NewIdentity`, store a private map for exact lookup, and return copied sorted slices.

Define the login-limiter contract so `Allow` atomically reserves an attempt in both failure buckets. Failed or interrupted attempts keep that reservation; `Success` releases the source reservation and clears the email+source failure bucket after session creation commits:

```go
type LoginAttempt struct { Email, Source string }
type AttemptLimiter interface {
    Allow(context.Context, LoginAttempt) (time.Duration, error)
    Success(context.Context, LoginAttempt) error
}

type Recorder interface {
    ObserveAuth(operation, outcome string)
    ObserveAuthorization(outcome string)
}
type NopRecorder struct{}
```

Validate nil contexts in public helpers that perform work. `NopRecorder` methods are no-ops and make observability an explicit injected dependency without a nil branch.

- [x] **Step 4: Verify and commit**

Run:

```bash
go test -race ./auth -count=1
go vet ./...
git diff --check
```

Commit:

```bash
git add auth
git commit -m "feat(auth): add identity contracts"
```

### Task 2: Argon2id Password Hashing

**Files:**
- Modify: `go.mod`
- Modify: `go.sum`
- Create: `auth/password/config.go`
- Create: `auth/password/options.go`
- Create: `auth/password/hasher.go`
- Test: `auth/password/hasher_test.go`
- Test: `auth/password/fuzz_test.go`

**Interfaces:**
- Consumes: caller passwords as exact byte sequences and an injectable `io.Reader`.
- Produces: `password.Config`, `password.DefaultConfig`, `password.Option`, `password.WithRandom`, `password.New`, `Hasher.Hash`, `Hasher.Verify`, and `Hasher.NeedsRehash`.

- [x] **Step 1: Pin the password dependency and preserve the Go directive**

Run:

```bash
go get golang.org/x/crypto@v0.58.0
go mod edit -go=1.26.0
```

- [x] **Step 2: Write failing PHC, bounds, rehash, and entropy tests**

Test the literal default PHC prefix, correct/wrong passwords, no trimming or normalization, unique salts, injected entropy failure, malformed field count, wrong algorithm/version, invalid Base64, and every boundary from the spec. Use a low but valid test configuration to keep the suite fast; separately assert `DefaultConfig()` returns `65536,3,2,16,32`.

```go
func TestHashVerifyAndNeedsRehash(t *testing.T) {
    current, err := password.New(password.Config{Memory: 8192, Iterations: 1, Parallelism: 1, SaltLength: 16, KeyLength: 32})
    if err != nil { t.Fatal(err) }
    encoded, err := current.Hash(" exact password ")
    if err != nil { t.Fatal(err) }
    if ok, err := current.Verify(" exact password ", encoded); err != nil || !ok { t.Fatalf("verify=%v err=%v", ok, err) }
    if ok, _ := current.Verify("exact password", encoded); ok { t.Fatal("password was trimmed") }
    stronger, _ := password.New(password.Config{Memory: 8192, Iterations: 2, Parallelism: 1, SaltLength: 16, KeyLength: 32})
    if needs, err := stronger.NeedsRehash(encoded); err != nil || !needs { t.Fatalf("needs=%v err=%v", needs, err) }
}
```

Seed fuzzing with valid and malformed PHC strings. Each fuzz call must return without panic, and must reject values outside Memory 8-256 MiB, Iterations 1-10, Parallelism 1-16, Salt/Key 16-64 bytes before calling Argon2id.

- [x] **Step 3: Verify RED**

Run: `go test ./auth/password -count=1`

Expected: compilation fails because `auth/password` does not exist.

- [x] **Step 4: Implement strict PHC behavior**

Define:

```go
type Config struct {
    Memory uint32
    Iterations uint32
    Parallelism uint8
    SaltLength uint32
    KeyLength uint32
}
func DefaultConfig() Config
type Option func(*options) error
func WithRandom(io.Reader) Option
func New(Config, ...Option) (*Hasher, error)
func (h *Hasher) Hash(string) (string, error)
func (h *Hasher) Verify(password, encoded string) (bool, error)
func (h *Hasher) NeedsRehash(encoded string) (bool, error)
```

Parse the exact six PHC components with bounded decimal parsing and `base64.RawStdEncoding.Strict()`. Validate parameters and encoded lengths before allocation. Use `subtle.ConstantTimeCompare`; return `(false, nil)` for a well-formed hash with a mismatched password, and a wrapped safe parser error for malformed hashes. Ordinary error text must not include the password, PHC string, salt, or derived key.

- [x] **Step 5: Verify and commit**

Run:

```bash
go test -race ./auth/password -count=1
go test ./auth/password -run '^Fuzz' -count=1
go vet ./...
go mod tidy -diff
git diff --check
```

Commit:

```bash
git add go.mod go.sum auth/password
git commit -m "feat(auth): add Argon2id passwords"
```

### Task 3: Strict Ed25519 Access Tokens

**Files:**
- Modify: `go.mod`
- Modify: `go.sum`
- Create: `auth/token/config.go`
- Create: `auth/token/options.go`
- Create: `auth/token/manager.go`
- Test: `auth/token/manager_test.go`
- Test: `auth/token/fuzz_test.go`

**Interfaces:**
- Consumes: `auth.Credential`, Ed25519 keys, canonical UUIDv7 subject/session identifiers, and injected UTC time.
- Produces: `token.Config`, `token.Issued`, `token.Option`, `token.WithClock`, `token.New`, `Manager.Issue`, and `Manager.Verify`; `*Manager` implements `auth.AccessVerifier`.

- [x] **Step 1: Pin JWT and UUID dependencies**

Run:

```bash
go get github.com/golang-jwt/jwt/v5@v5.3.1
go get github.com/google/uuid@v1.6.0
go mod edit -go=1.26.0
```

- [x] **Step 2: Write failing signing, verification, and rotation tests**

Generate Ed25519 keys inside tests. Fix the clock at a literal UTC instant and assert exact `iat`, `nbf`, and `exp`; inspect claims to prove email/roles/permissions are absent. Cover unknown/empty `kid`, wrong public key, `none`, HS256 and RS256 algorithm substitution, missing each required claim, wrong issuer/audience, expired/not-yet-valid tokens, inconsistent time order, noncanonical UUIDs, more than 8 KiB, nil context, key-copy isolation, TTL/leeway bounds, and errors that omit a credential sentinel.

```go
func TestIssueAndVerifyMinimalClaims(t *testing.T) {
    manager := newTestManager(t, time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC))
    issued, err := manager.Issue(context.Background(), testUserID, testFamilyID)
    if err != nil { t.Fatal(err) }
    credential, err := manager.Verify(context.Background(), issued.Token)
    if err != nil { t.Fatal(err) }
    if credential.SubjectID() != testUserID || credential.SessionID() != testFamilyID || issued.ExpiresAt.Sub(issued.IssuedAt) != 15*time.Minute {
        t.Fatalf("issued=%+v credential=%+v", issued, credential)
    }
}
```

Add a rotation test with active `kid=new`, public keys `old` and `new`: old signed tokens verify, new issues use `new`, and removing `old` rejects only old tokens.

- [x] **Step 3: Verify RED**

Run: `go test ./auth/token -count=1`

Expected: compilation fails because `auth/token` does not exist.

- [x] **Step 4: Implement a fixed-method Manager**

Define:

```go
type Config struct {
    Issuer string
    Audiences []string
    ActiveKeyID string
    PrivateKey ed25519.PrivateKey
    PublicKeys map[string]ed25519.PublicKey
    TTL time.Duration
    Leeway time.Duration
}
type Issued struct { Token string; IssuedAt, ExpiresAt time.Time }
func New(Config, ...Option) (*Manager, error)
func WithClock(func() time.Time) Option
func (m *Manager) Issue(context.Context, string, string) (Issued, error)
func (m *Manager) Verify(context.Context, string) (auth.Credential, error)
```

Normalize zero TTL/leeway to 15 minutes/30 seconds; validate TTL 1 minute-1 hour and leeway 0-5 minutes. Copy every key slice/map. Validate `kid` against 1-64 `[A-Za-z0-9._-]`, ensure the active public key equals `PrivateKey.Public()`, and require nonempty bounded issuer/audiences.

Use `jwt.NewParser` with valid method `EdDSA`, required expiration, issuer, audience, leeway, and injected time. Require 1-16 unique audiences; issuer and each audience contain 1-256 bytes with no ASCII control characters. Manually require `iat`, `nbf`, `jti`, `sid`, canonical version-7 UUIDs, and `iat <= nbf <= exp`. Generate `jti` with `uuid.NewV7`. Wrap errors in a private safe operation error whose `Error()` contains only the operation and whose `Unwrap()` retains the cause.

- [x] **Step 5: Verify and commit**

Run:

```bash
go test -race ./auth/token -count=1
go test ./auth/token -run '^Fuzz' -count=1
go vet ./...
go mod tidy -diff
git diff --check
```

Commit:

```bash
git add go.mod go.sum auth/token
git commit -m "feat(auth): add Ed25519 access tokens"
```

### Task 4: High-Entropy Refresh Token Primitives

**Files:**
- Create: `auth/refresh/refresh.go`
- Test: `auth/refresh/refresh_test.go`
- Test: `auth/refresh/fuzz_test.go`

**Interfaces:**
- Consumes: `crypto/rand.Reader` by default or an injected `io.Reader`.
- Produces: `refresh.Token`, `refresh.Option`, `refresh.WithRandom`, `refresh.Generate`, and `refresh.Digest`.

- [x] **Step 1: Write failing canonical encoding and digest tests**

Assert 32 bytes become exactly 43 unpadded Base64URL characters, two generated values differ, deterministic input produces a literal SHA-256 digest, entropy read failures are safe, and Digest rejects empty, padded, invalid-alphabet, short, long, or noncanonical encodings without echoing input.

```go
func TestGenerateAndDigest(t *testing.T) {
    generated, err := refresh.Generate()
    if err != nil { t.Fatal(err) }
    if len(generated.Plaintext) != 43 { t.Fatalf("length=%d", len(generated.Plaintext)) }
    digest, err := refresh.Digest(generated.Plaintext)
    if err != nil || digest != generated.Digest { t.Fatalf("digest=%x err=%v", digest, err) }
}
```

Seed `FuzzDigest` with valid, padded, truncated, Unicode, and very long values and assert no panic.

- [x] **Step 2: Verify RED**

Run: `go test ./auth/refresh -count=1`

Expected: compilation fails because `auth/refresh` does not exist.

- [x] **Step 3: Implement generation and strict parsing**

```go
type Token struct { Plaintext string; Digest [32]byte }
type Option func(*options) error
func WithRandom(io.Reader) Option
func Generate(...Option) (Token, error)
func Digest(string) ([32]byte, error)
```

Use `io.ReadFull` for exactly 32 random bytes and `base64.RawURLEncoding.Strict()`. Digest only after decoding and confirming exactly 32 bytes; compute SHA-256 over decoded bytes. Keep raw values out of every error.

- [x] **Step 4: Verify and commit**

Run:

```bash
go test -race ./auth/refresh -count=1
go test ./auth/refresh -run '^Fuzz' -count=1
go vet ./...
git diff --check
```

Commit:

```bash
git add auth/refresh
git commit -m "feat(auth): add refresh token primitives"
```

### Task 5: Bounded Single-Process Login Limiter

**Files:**
- Create: `auth/limit/config.go`
- Create: `auth/limit/memory.go`
- Test: `auth/limit/memory_test.go`

**Interfaces:**
- Consumes: `auth.LoginAttempt`, context cancellation, and an injected clock.
- Produces: `limit.Config`, `limit.Option`, `limit.WithClock`, `limit.NewMemory`; `*Memory` implements `auth.AttemptLimiter`.

- [x] **Step 1: Write failing threshold, expiry, capacity, and concurrency tests**

Use a mutex-protected fake clock. Assert attempts one through five for a combination are allowed, attempt six returns positive retry time, 50 distinct emails from one source are allowed, attempt 51 is blocked, success clears only the combination bucket, another source remains independent, expiry restores capacity, invalid attempts/config/nil contexts fail, and no stored key contains the email or source plaintext.

Run 100 goroutines against a limit of five and assert exactly five return zero retry time. Fill `MaxEntries`, submit a new high-cardinality key, and assert fail-closed behavior without map growth.

- [x] **Step 2: Verify RED**

Run: `go test ./auth/limit -count=1`

Expected: compilation fails because `auth/limit` does not exist.

- [x] **Step 3: Implement a bounded fixed-window limiter**

```go
type Config struct {
    Window time.Duration
    CombinationLimit int
    SourceLimit int
    MaxEntries int
}
func NewMemory(Config, ...Option) (*Memory, error)
func WithClock(func() time.Time) Option
func (m *Memory) Allow(context.Context, auth.LoginAttempt) (time.Duration, error)
func (m *Memory) Success(context.Context, auth.LoginAttempt) error
```

Zero values default to 15 minutes, 5, 50, and 10,000 entries. Store only SHA-256 keys with distinct domain prefixes for combination/source buckets. Under one mutex, remove expired entries, check capacity, check both counters, and increment both atomically. When blocked, do not increment. `Success` decrements the source reservation by one and deletes the combination key; any previous failures in the source bucket remain counted. Never start a cleanup goroutine.

- [x] **Step 4: Verify and commit**

Run:

```bash
go test -race ./auth/limit -count=1
go vet ./...
git diff --check
```

Commit:

```bash
git add auth/limit
git commit -m "feat(auth): add bounded login limiter"
```

### Task 6: Gin Authentication and Authorization

**Files:**
- Create: `transport/gin/authentication.go`
- Test: `transport/gin/authentication_test.go`

**Interfaces:**
- Consumes: `auth.AccessVerifier`, `auth.IdentityResolver`, optional `auth.Recorder`, existing `Abort`/`ErrorHandler`, and `logging.WithUserID`.
- Produces: `gintransport.AuthOption`, `gintransport.WithAuthRecorder`, `gintransport.NewAuthMiddleware`, `AuthMiddleware.Authenticate`, and `AuthMiddleware.RequirePermissions`.

- [x] **Step 1: Write failing HTTP middleware contracts**

Build routers with `RequestID`, authentication/authorization, and `ErrorHandler`. Cover no header, multiple headers, wrong scheme/casing, empty token, extra fields, invalid token, resolver failure, disabled/revoked simulation, valid Identity context, user ID logging context, exact all-permission behavior, nil dependencies, invalid permission configuration, recorder calls, and preservation of wrapped causes inside Gin while responses stay safe.

```go
func TestAuthenticationInjectsCurrentIdentity(t *testing.T) {
    middleware := newTestAuthMiddleware(t, validVerifier(), validResolver("users.read"))
    router := gin.New()
    router.Use(gintransport.ErrorHandler(), middleware.Authenticate())
    router.GET("/me", func(c *gin.Context) {
        identity, ok := auth.IdentityFromContext(c.Request.Context())
        if !ok { t.Fatal("identity missing") }
        c.JSON(http.StatusOK, gin.H{"user_id": identity.SubjectID()})
    })
    recorder := performAuthorizedRequest(router, "/me")
    if recorder.Code != http.StatusOK { t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body) }
}
```

Assert every 401 includes `WWW-Authenticate: Bearer`, uses `unauthenticated`, and contains neither a token sentinel nor verifier/resolver native text. Assert authenticated missing permissions returns `permission_denied` 403 without the Bearer challenge.

- [x] **Step 2: Verify RED**

Run: `go test ./transport/gin -run 'TestAuthentication|TestAuthorization' -count=1`

Expected: compilation fails because the middleware API is absent.

- [x] **Step 3: Implement one explicit middleware object**

```go
type AuthOption func(*authOptions) error
func WithAuthRecorder(auth.Recorder) AuthOption
func NewAuthMiddleware(auth.AccessVerifier, auth.IdentityResolver, ...AuthOption) (*AuthMiddleware, error)
func (m *AuthMiddleware) Authenticate() gin.HandlerFunc
func (m *AuthMiddleware) RequirePermissions(...string) (gin.HandlerFunc, error)
```

Read `c.Request.Header.Values("Authorization")` and require exactly one value with exactly two space-separated fields and case-sensitive `Bearer`. Verify, resolve using credential subject/session, construct a request context containing both `auth.Identity` and `logging.WithUserID`, and never store Identity only in Gin's untyped key map.

Create safe `apperr.Error` values for 401/403, attach them through `Abort`, and set the challenge before aborting. Record only fixed outcomes: `success`, `missing`, `invalid`, `resolver_error`, `allowed`, and `denied`.

- [x] **Step 4: Verify and commit**

Run:

```bash
go test -race ./transport/gin -count=1
go vet ./...
git diff --check
```

Commit:

```bash
git add transport/gin/authentication.go transport/gin/authentication_test.go
git commit -m "feat(http): add authentication middleware"
```

### Task 7: Bounded Authentication Metrics

**Files:**
- Create: `observability/prometheus/auth.go`
- Test: `observability/prometheus/auth_test.go`

**Interfaces:**
- Consumes: the `auth.Recorder` contract and existing `HTTPMetrics.Register`.
- Produces: `prometheus.NewAuthMetrics() *AuthMetrics`; `*AuthMetrics` implements both `auth.Recorder` and Prometheus `Collector`.

- [x] **Step 1: Write failing collector and allowlist tests**

Record login success, refresh replay, and authorization denial, register into `HTTPMetrics`, scrape its private Handler, and assert exact metrics:

```text
tenon_auth_operations_total{operation="login",outcome="success"} 1
tenon_auth_operations_total{operation="refresh",outcome="replay"} 1
tenon_authorization_decisions_total{outcome="denied"} 1
```

Pass attacker-controlled operation/outcome strings and assert they map to literal `other` rather than appearing as labels. Assert duplicate registration retains `AlreadyRegisteredError` through wrapping.

- [x] **Step 2: Verify RED**

Run: `go test ./observability/prometheus -run 'TestAuthMetrics' -count=1`

Expected: compilation fails because `NewAuthMetrics` is absent.

- [x] **Step 3: Implement the two-counter collector**

Use private `CounterVec` instances and implement `Describe`/`Collect`. Allow operations only from `authentication`, `login`, `refresh`, `logout`, `logout_all`, `bootstrap`, `user_create`, `user_update`, `user_disable`, and `role_replace`. Allow auth outcomes only from `success`, `missing`, `invalid`, `invalid_credentials`, `rate_limited`, `resolver_error`, `replay`, `revoked`, `conflict`, and `error`; authorization outcomes are only `allowed`, `denied`, and `missing`. Map every unknown value to `other` before label lookup.

- [x] **Step 4: Verify and commit**

Run:

```bash
go test -race ./observability/prometheus -count=1
go vet ./...
git diff --check
```

Commit:

```bash
git add observability/prometheus/auth.go observability/prometheus/auth_test.go
git commit -m "feat(observability): add auth metrics"
```

### Task 8: Identity Models and Reversible Dialect Migrations

**Files:**
- Create: `examples/identity/internal/model/models.go`
- Create: `examples/identity/migrations/embed.go`
- Create: `examples/identity/migrations/mysql/00001_identity.sql`
- Create: `examples/identity/migrations/postgres/00001_identity.sql`
- Create: `examples/identity/migrations/sqlite/00001_identity.sql`
- Test: `examples/identity/migrations/migrations_test.go`

**Interfaces:**
- Consumes: `database/migrate.Runner`, UUID strings, and native timestamp/binary types.
- Produces: seven GORM persistence models and embedded reversible migrations with identical logical schema/catalog data.

- [x] **Step 1: Write failing SQLite migration and model tests**

Open a temporary pure-Go SQLite database, run embedded `sqlite` migrations, and assert all seven tables, unique email/role/permission/digest/parent constraints, foreign keys, fixed catalog rows, and reversible `DownTo(0)`. Assert the `admin` role owns exactly four permissions and no model invokes `AutoMigrate`.

Use fixed seed IDs:

```text
admin role:       019b14d8-0000-7000-8000-000000000001
users.read:       019b14d8-0000-7000-8000-000000000002
users.write:      019b14d8-0000-7000-8000-000000000003
roles.read:       019b14d8-0000-7000-8000-000000000004
permissions.read: 019b14d8-0000-7000-8000-000000000005
```

- [x] **Step 2: Verify RED**

Run: `CGO_ENABLED=0 go test ./examples/identity/migrations -count=1`

Expected: compilation fails because the Identity migrations package does not exist.

- [x] **Step 3: Implement models and all three SQL migrations**

Define `User`, `Role`, `Permission`, `UserRole`, `RolePermission`, `TokenFamily`, and `RefreshToken`, with explicit `TableName` methods. Models contain persistence fields/tags only and no hooks or business logic.

Every dialect creates, in dependency order:

```text
users(id PK, email UNIQUE, password_hash, status CHECK active|disabled, created_at, updated_at)
roles(id PK, key UNIQUE, name, description, created_at, updated_at)
permissions(id PK, key UNIQUE, description, created_at, updated_at)
user_roles(user_id, role_id, PRIMARY KEY pair, both FKs)
role_permissions(role_id, permission_id, PRIMARY KEY pair, both FKs)
token_families(id PK, user_id FK, expires_at, revoked_at, revoke_reason, created_at, last_used_at)
refresh_tokens(id PK, family_id FK, parent_id UNIQUE self-FK, token_digest UNIQUE 32 bytes, expires_at, used_at, revoked_at, created_at)
```

Use `CHAR(36)` and `BINARY(32)` in MySQL, `VARCHAR(36)` and `BYTEA` in PostgreSQL, and `TEXT` and `BLOB` in SQLite. Add indexes for normalized email, Family user/status lookup, Refresh Family lookup, and expiration cleanup. Down drops in reverse dependency order. Seed the exact IDs and role-permission pairs above in Up; do not seed a user.

- [x] **Step 4: Verify and commit**

Run:

```bash
CGO_ENABLED=0 go test -race ./examples/identity/migrations -count=1
go vet ./...
test -z "$(rg -l 'AutoMigrate' examples/identity --glob '!**/*_test.go' || true)"
git diff --check
```

Commit:

```bash
git add examples/identity/internal/model examples/identity/migrations
git commit -m "feat(identity): add models and migrations"
```

### Task 9: Transactional Session Repository and Live Identity Resolver

**Files:**
- Create: `examples/identity/internal/service/auth_repository.go`
- Create: `examples/identity/internal/repository/repository.go`
- Create: `examples/identity/internal/repository/auth.go`
- Test: `examples/identity/internal/repository/auth_test.go`

**Interfaces:**
- Consumes: Task 8 models, native `*gorm.DB`, `gormdb.WithTransaction`, Refresh digests, and a prepare-before-commit callback.
- Produces: `service.AuthRepository`, `service.LoginUser`, `service.FamilyInput`, `service.RefreshInput`, `service.RotationOutcome`, `service.RotationResult`, `repository.New`, and `*Repository.Resolve`; `*Repository` implements `auth.IdentityResolver`.

- [x] **Step 1: Define the port in failing repository tests**

The service-owned port is:

```go
type LoginUser struct { ID, PasswordHash, Status string }
type FamilyInput struct { ID string; ExpiresAt, CreatedAt time.Time }
type RefreshInput struct { ID string; Digest [32]byte; CreatedAt time.Time }
type RotationOutcome string
const (
    RotationInvalid RotationOutcome = "invalid"
    RotationRotated RotationOutcome = "rotated"
    RotationReplay  RotationOutcome = "replay"
)
type RotationResult struct { Outcome RotationOutcome; UserID, FamilyID string; FamilyExpiresAt time.Time }

type AuthRepository interface {
    FindLoginUser(context.Context, string) (LoginUser, error)
    CreateLoginSession(context.Context, string, string, *string, FamilyInput, RefreshInput) error
    RotateRefresh(context.Context, [32]byte, RefreshInput, time.Time, func(string, string) error) (RotationResult, error)
    RevokeByDigest(context.Context, [32]byte, time.Time, string) error
    RevokeAll(context.Context, string, time.Time, string) error
    PurgeExpired(context.Context, time.Time) (int64, error)
}
```

Write SQLite tests for normalized lookup; transaction-time user status and expected-hash revalidation; atomic password upgrade plus Family creation; concurrent disable/password-change rejection; one-child constraint; valid rotation; expired/revoked/unknown outcomes; replay that commits Family revocation while returning `RotationReplay`; callback failure rolling back use/child creation; idempotent current/all revocation; explicit `PurgeExpired` deleting only Families older than the supplied retention cutoff with their child Tokens; and Resolver rejecting disabled, expired, revoked, mismatched users while returning deduplicated permissions for a valid session.

- [x] **Step 2: Verify RED**

Run: `CGO_ENABLED=0 go test ./examples/identity/internal/repository -count=1`

Expected: compilation fails because repository/service port packages do not exist.

- [x] **Step 3: Implement explicit transactional persistence**

`repository.New(db *gorm.DB) (*Repository, error)` rejects nil and never migrates. Use `WithContext` on every query. `CreateLoginSession` locks and reloads the user inside one transaction, requires `status=active` and a password hash equal to the expected hash from login verification, optionally writes the upgraded hash, then creates Family/token. A concurrent disable or password change aborts session creation. Repository assigns the method's user ID and Family expiry to the new persistence rows instead of trusting duplicate caller fields.

`RotateRefresh` locks the token and Family rows, reduces all invalid states to `RotationInvalid`, and handles used-token replay by updating Family revocation and returning `RotationReplay` with a nil transaction callback error so commit occurs. For a valid token, call `prepare(userID, familyID)` before mutation; if it fails, return the error so the transaction rolls back. Then atomically mark used and insert the supplied child using the locked Token ID as `parent_id`, the locked Family ID as `family_id`, and the Family absolute expiry as `expires_at`; never accept those three values from the caller.

`Resolve` joins user, Family, user roles, role permissions, and permissions, requiring active user, matching Family user, nonrevoked Family, and `expires_at > now`. Return `auth.NewIdentity`; ordinary error strings contain only fixed operation names.

`PurgeExpired` deletes only Families whose absolute expiry is at or before the caller-supplied cutoff; foreign-key cascade removes their Refresh Tokens. It never starts a timer or background goroutine.

- [x] **Step 4: Verify and commit**

Run:

```bash
CGO_ENABLED=0 go test -race ./examples/identity/internal/repository -count=1
go vet ./...
git diff --check
```

Commit:

```bash
git add examples/identity/internal/service/auth_repository.go examples/identity/internal/repository
git commit -m "feat(identity): add session repository"
```

### Task 10: Authentication Service, Rotation, and Safe Audit Events

**Files:**
- Create: `examples/identity/internal/service/options.go`
- Create: `examples/identity/internal/service/errors.go`
- Create: `examples/identity/internal/service/email.go`
- Create: `examples/identity/internal/service/auth.go`
- Test: `examples/identity/internal/service/auth_test.go`

**Interfaces:**
- Consumes: `service.AuthRepository`, `password.Hasher`, `token.Manager`, `auth.AttemptLimiter`, `auth.Recorder`, contextual `slog`, explicit tracer provider, clock, and UUID generator.
- Produces: `service.AuthConfig`, `service.AuthOption`, `service.AuthService`, `service.TokenPair`, `service.NewAuthService`, `Login`, `Refresh`, `Logout`, and `LogoutAll`.

- [x] **Step 1: Write failing service tests with narrow fakes**

Use low valid Argon2 parameters and fixed time/UUID generation. Assert:

- valid email/password creates a 30-day Family and returns a 15-minute Access Token plus one Refresh Token;
- nonexistent, wrong-password, disabled, and malformed stored hash all execute one Verify path and return identical `invalid_credentials` fields without email/native text;
- 12 and 128-byte passwords pass while 11 and 129 fail validation;
- successful old parameters pass upgraded hash and expected old hash to the repository before returning tokens;
- limiter denial returns 429 and `Retry-After` data, limiter failure fails closed, and Success occurs only after session commit;
- refresh supplies a prepare callback, returns rotated material, maps invalid/replay to the same 401, records replay distinctly, and never returns material when prepare/repository fails;
- current logout is idempotent and all-session logout uses the authenticated subject;
- audit logs and in-memory spans contain stable operation/outcome, user/Family IDs where permitted, Request/Trace IDs, and no email/password/token/digest/native error sentinel.

- [x] **Step 2: Verify RED**

Run: `go test ./examples/identity/internal/service -run 'TestAuth' -count=1`

Expected: compilation fails because `AuthService` is absent.

- [x] **Step 3: Implement exact service APIs and safe errors**

```go
type TokenPair struct {
    TokenType string
    AccessToken string
    AccessExpiresAt time.Time
    RefreshToken string
    RefreshExpiresAt time.Time
}
type AuthConfig struct { FamilyTTL time.Duration }
func NewAuthService(AuthRepository, *password.Hasher, *token.Manager, auth.AttemptLimiter, auth.Recorder, AuthConfig, ...AuthOption) (*AuthService, error)
func WithAuthLogger(*slog.Logger) AuthOption
func WithAuthTracerProvider(trace.TracerProvider) AuthOption
func WithAuthClock(func() time.Time) AuthOption
func WithAuthIDGenerator(func() (string, error)) AuthOption
func (s *AuthService) Login(context.Context, string, string, string) (TokenPair, error)
func (s *AuthService) Refresh(context.Context, string) (TokenPair, error)
func (s *AuthService) Logout(context.Context, string) error
func (s *AuthService) LogoutAll(context.Context, string) error
```

Zero `FamilyTTL` defaults to 30 days; accept 1 hour through 365 days. Options default to `slog.Default`, a no-op provider, UTC now, and canonical `uuid.NewV7` ID generation.

Normalize email by trim, `net/mail` syntax validation without display names, and whole-string lowercase. Build one Dummy Hash in `NewAuthService`. Generate/sign all login material before the repository transaction and return only after commit. During refresh, create child material first and sign Access Token inside `RotateRefresh`'s prepare callback so signing failure leaves the old token usable.

Build fixed `apperr.Error` responses: `invalid_credentials` 401, `unauthenticated` 401, `rate_limited` 429, `validation_error` 400, and safe 500/503. Do not place causes in logs; preserve them only through error wrapping.

- [x] **Step 4: Verify and commit**

Run:

```bash
go test -race ./examples/identity/internal/service -run 'TestAuth' -count=1
go vet ./...
git diff --check
```

Commit:

```bash
git add examples/identity/internal/service
git commit -m "feat(identity): add authentication service"
```

### Task 11: User and RBAC Management

**Files:**
- Create: `examples/identity/internal/service/users.go`
- Create: `examples/identity/internal/repository/users.go`
- Test: `examples/identity/internal/service/users_test.go`
- Test: `examples/identity/internal/repository/users_test.go`

**Interfaces:**
- Consumes: the shared Repository, `password.Hasher`, auth Recorder, UUID generation, and fixed catalog keys.
- Produces: `service.UserRepository`, `service.UserService`, user/role/permission DTOs, pagination, `Create`, `Get`, `List`, `UpdateEmail`, `Disable`, `ReplaceRoles`, `ListRoles`, `ListPermissions`, and `BootstrapAdmin`.

- [x] **Step 1: Write failing Repository and Service behavior tests**

Define and test:

```go
type Page struct { Limit, Offset int }
type User struct { ID, Email, Status string; CreatedAt, UpdatedAt time.Time; Roles []Role }
type Role struct { ID, Key, Name, Description string }
type Permission struct { ID, Key, Description string }

type UserRepository interface {
    CreateUser(context.Context, UserCreateRecord) (User, error)
    GetUser(context.Context, string) (User, error)
    ListUsers(context.Context, Page) ([]User, error)
    UpdateEmail(context.Context, string, string, time.Time) (User, error)
    DisableUser(context.Context, string, time.Time) error
    ReplaceRoles(context.Context, string, []string, time.Time) error
    ListRoles(context.Context) ([]Role, error)
    ListPermissions(context.Context) ([]Permission, error)
    BootstrapAdmin(context.Context, UserCreateRecord, string) (User, error)
}
```

Repository tests cover unique email classification, stable ordering, bounded limit/offset, not found, normalized update conflict, atomic disable plus all-Family revocation, role-ID validation and replacement rollback, fixed catalog listing, and Bootstrap assignment to role key `admin` without modifying an existing email.

Service tests cover password hashing without response leakage, pagination default 50/max 100, canonical UUID validation, email normalization, 404/409 mappings, no physical delete, exact role replacement, and audit/metrics redaction.

- [x] **Step 2: Verify RED**

Run: `CGO_ENABLED=0 go test ./examples/identity/internal/repository ./examples/identity/internal/service -run 'TestUser|TestRole|TestBootstrap' -count=1`

Expected: compilation fails because user/RBAC APIs are absent.

- [x] **Step 3: Implement management transactions and services**

`DisableUser` updates only active users and revokes every nonrevoked Family in the same transaction. `ReplaceRoles` verifies every supplied role ID exists before deleting old joins, deduplicates IDs, and then inserts the complete replacement set. `BootstrapAdmin` creates and assigns in one transaction and returns a conflict for an existing normalized email; it never resets credentials.

`UserService` validates input before hashing, maps `gormdb.Classify` to safe application errors, and never returns `PasswordHash`. User listing orders by `created_at,id` and enforces `Limit` 1-100 and nonnegative offset. Implement the exact service surface:

```go
func NewUserService(UserRepository, *password.Hasher, auth.Recorder, ...UserOption) (*UserService, error)
func WithUserLogger(*slog.Logger) UserOption
func WithUserTracerProvider(trace.TracerProvider) UserOption
func WithUserClock(func() time.Time) UserOption
func WithUserIDGenerator(func() (string, error)) UserOption
func (s *UserService) Create(context.Context, string, string) (User, error)
func (s *UserService) Get(context.Context, string) (User, error)
func (s *UserService) List(context.Context, Page) ([]User, error)
func (s *UserService) UpdateEmail(context.Context, string, string) (User, error)
func (s *UserService) Disable(context.Context, string) error
func (s *UserService) ReplaceRoles(context.Context, string, []string) error
func (s *UserService) ListRoles(context.Context) ([]Role, error)
func (s *UserService) ListPermissions(context.Context) ([]Permission, error)
func (s *UserService) BootstrapAdmin(context.Context, string, string) (User, error)
```

- [x] **Step 4: Verify and commit**

Run:

```bash
CGO_ENABLED=0 go test -race ./examples/identity/internal/repository ./examples/identity/internal/service -count=1
go vet ./...
git diff --check
```

Commit:

```bash
git add examples/identity/internal/repository/users.go examples/identity/internal/repository/users_test.go examples/identity/internal/service/users.go examples/identity/internal/service/users_test.go
git commit -m "feat(identity): add user and RBAC services"
```

### Task 12: Strict JSON Identity HTTP API

**Files:**
- Create: `examples/identity/internal/http/handler.go`
- Create: `examples/identity/internal/http/routes.go`
- Test: `examples/identity/internal/http/http_test.go`

**Interfaces:**
- Consumes: Task 6 `AuthMiddleware`, Task 10 `AuthService`, Task 11 `UserService`, existing Gin `Abort`/`ErrorHandler`, and trusted `ClientIP`.
- Produces: narrow `identityhttp.AuthService`/`UserService` handler ports, `identityhttp.New`, `Handler.RegisterRoutes(gin.IRoutes) error`, and the exact `/v1` API from the spec.

- [x] **Step 1: Write failing endpoint and redaction tests**

Use fake services and real auth middleware. Cover strict JSON content type/body size/unknown fields/trailing values; login/refresh token response shape and `Cache-Control: no-store`; logout 204; logout-all/me authentication; list default/max pagination; create/get/update/disable/replace-roles; role/permission lists; exact permission gates; 400/401/403/404/409/429; `WWW-Authenticate`; `Retry-After`; and request cancellation.

For every error path, combine recorder body, headers, captured logs, and spans and assert absence of password, email-existence sentinel, Access/Refresh Token, digest, PHC hash, and native database text.

- [x] **Step 2: Verify RED**

Run: `go test ./examples/identity/internal/http -count=1`

Expected: compilation fails because the HTTP package does not exist.

- [x] **Step 3: Implement routes and bounded decoding**

Define handler-owned interfaces containing only the methods used from Tasks 10-11, then construct explicitly:

```go
func New(AuthService, UserService, *gintransport.AuthMiddleware) (*Handler, error)
func (h *Handler) RegisterRoutes(gin.IRoutes) error
```

Register exactly:

```text
POST /v1/auth/login
POST /v1/auth/refresh
POST /v1/auth/logout
POST /v1/auth/logout-all
GET  /v1/auth/me
GET/POST /v1/users
GET/PATCH /v1/users/:id
POST /v1/users/:id/disable
PUT  /v1/users/:id/roles
GET  /v1/roles
GET  /v1/permissions
```

Use `http.MaxBytesReader` at 64 KiB, `json.Decoder.DisallowUnknownFields`, and require EOF after one value. Login passes `c.ClientIP()` as source. Set `Cache-Control: no-store` on every auth-token response and never echo password fields. Parse `limit`/`offset` as decimal integers with default 50/0 and max 100.

Compose middleware per route: Authentication for `/me`, `logout-all`, and every management endpoint; `users.read`, `users.write`, `roles.read`, and `permissions.read` exactly as specified. Use `gintransport.Abort` for all service errors.

- [x] **Step 4: Verify and commit**

Run:

```bash
go test -race ./examples/identity/internal/http -count=1
go vet ./...
git diff --check
```

Commit:

```bash
git add examples/identity/internal/http
git commit -m "feat(identity): add JSON API"
```

### Task 13: Explicit Migration, Bootstrap, and Runnable Server

**Files:**
- Create: `examples/identity/internal/appconfig/config.go`
- Create: `examples/identity/internal/appconfig/config_test.go`
- Create: `examples/identity/migrate/main.go`
- Create: `examples/identity/migrate/main_test.go`
- Create: `examples/identity/bootstrap/main.go`
- Create: `examples/identity/bootstrap/main_test.go`
- Create: `examples/identity/server/main.go`
- Create: `examples/identity/server/main_test.go`

**Interfaces:**
- Consumes: every Phase 1-4 public API, environment configuration, embedded migrations, OS signals, and safe output writers.
- Produces: three runnable commands with MySQL default, explicit PostgreSQL/SQLite selection, no implicit migration/bootstrap, health/metrics, and graceful shutdown.

- [x] **Step 1: Write failing configuration and command tests**

Configuration tests require:

```text
TENON_DATABASE_DIALECT=mysql|postgres|sqlite (default mysql)
TENON_DATABASE_DSN
TENON_AUTH_ISSUER
TENON_AUTH_AUDIENCE
TENON_AUTH_ACTIVE_KID
TENON_AUTH_PRIVATE_KEY_BASE64       (64 raw Ed25519 bytes)
TENON_AUTH_PUBLIC_KEYS_JSON         ({"kid":"base64-32-byte-public-key"})
TENON_HTTP_ADDR                     (server only)
TENON_BOOTSTRAP_ADMIN_EMAIL         (bootstrap only)
TENON_BOOTSTRAP_ADMIN_PASSWORD      (bootstrap only)
```

Reject missing/invalid values with static messages that omit supplied secrets. Verify the active public key matches the private key. Migration accepts exactly `up|down|status|version`; bootstrap accepts no arguments, requires explicit migrated schema, creates one admin, rejects a duplicate without reset, and never writes credentials. Server startup with missing/pending schema fails without mutation. A migrated schema with no administrator may start but must not create one; after explicit bootstrap it serves authenticated administration flows and exits zero on SIGTERM.

- [x] **Step 2: Verify RED**

Run: `CGO_ENABLED=0 go test ./examples/identity/... -count=1`

Expected: compilation fails because commands and shared application config do not exist.

- [x] **Step 3: Implement safe shared configuration**

Decode strict standard Base64 private/public key bytes and strict JSON key maps with unknown/trailing input rejection. Return parsed `gorm.Dialector`, `migrate.Dialect`, directory, `token.Config`, and durations without retaining raw environment strings. MySQL must use `mysql.New(mysql.Config{DSN: dsn, SkipInitializeWithVersion: true})`; validate PostgreSQL DSNs with `pgx.ParseConfig` before `postgres.Open`; SQLite uses `glebarez/sqlite`.

- [x] **Step 4: Implement the three explicit commands**

Migration mirrors the existing database example but selects Identity migrations. Bootstrap starts the database, constructs a schema Checker, runs `Check`, constructs Hasher/Repository/UserService, and calls `BootstrapAdmin`; it does not run migrations. The server wires telemetry, database, Checker, health, HTTP/Auth metrics, Hasher, Token Manager, memory limiter with a documented single-process boundary, Repository, both services, middleware, handlers, readiness shutdown, and `app.New` in correct lifecycle order.

Use `SetTrustedProxies(nil)` in the reference server. Terminal errors are fixed safe messages because DSNs and key parsers can carry secrets in native causes.

- [x] **Step 5: Verify SQLite binary workflow and commit**

Run:

```bash
CGO_ENABLED=0 go test -race ./examples/identity/... -count=1
CGO_ENABLED=0 go build -o /tmp/tenon-identity-migrate ./examples/identity/migrate
CGO_ENABLED=0 go build -o /tmp/tenon-identity-bootstrap ./examples/identity/bootstrap
CGO_ENABLED=0 go build -o /tmp/tenon-identity-server ./examples/identity/server
go vet ./...
git diff --check
```

Execute against a temporary SQLite file: pending startup fails without tables, migration Up succeeds, bootstrap creates admin, login/user/RBAC/refresh/replay endpoints behave as specified, SIGTERM exits zero, and migration Down returns version zero.

Commit:

```bash
git add examples/identity/internal/appconfig examples/identity/migrate examples/identity/bootstrap examples/identity/server
git commit -m "feat(identity): add runnable example"
```

### Task 14: Real MySQL and PostgreSQL Identity Contracts

**Files:**
- Create: `examples/identity/integration_test.go`
- Modify: `README.md`

**Interfaces:**
- Consumes: external `TENON_TEST_MYSQL_DSN`/`TENON_TEST_POSTGRES_DSN` or Testcontainers MySQL 8.4/PostgreSQL 17, the embedded migrations, Repository, services, and auth primitives.
- Produces: shared production-dialect contracts and documented Apple `container` execution.

- [x] **Step 1: Write build-tagged shared integration contracts**

For each dialect, create an empty disposable database, apply Identity migrations, and run one shared contract that proves:

- fixed roles/permissions and all foreign/unique constraints;
- administrator bootstrap and normalized login;
- live resolver permissions and immediate role/disable changes;
- two independent Families;
- successful rotation and current/all revocation;
- two concurrent refreshes using one token leave exactly one Family revoked and every resulting credential unusable;
- replay in one Family leaves the second Family valid;
- migration Down removes every Identity table.

Bound every operation with context timeouts and coordinate concurrency with channels rather than sleeps. Reuse Phase 3's safe external PostgreSQL DSN parser and external-DSN/Testcontainers fallback behavior.

- [x] **Step 2: Verify contracts on real databases**

Run:

```bash
go test -tags=integration ./examples/identity -count=1
```

When Docker is unavailable, start `mysql:8.4` and `postgres:17` using Apple `container`, export the two existing external DSNs, recreate databases between destructive groups, and run the same test code. Provisioning can differ; database engines and assertions cannot.

- [x] **Step 3: Document usage and security boundaries**

Update README with:

- Ed25519 key generation/encoding and `kid` rotation workflow;
- explicit migrate -> bootstrap -> server commands;
- JSON client token-storage responsibility and no Cookie/CSRF support;
- 15-minute Access and 30-day absolute Refresh defaults;
- live authorization behavior, logout/replay semantics, fixed RBAC catalog, and no public registration/recovery;
- built-in limiter single-process boundary and distributed production requirement;
- MySQL default, PostgreSQL production option, SQLite local/test/single-process limitation;
- safe external DSN integration commands.

- [x] **Step 4: Verify and commit**

Run:

```bash
go test -race ./... -count=1
CGO_ENABLED=0 go test ./... -count=1
go test -tags=integration ./examples/identity -count=1
go vet ./...
go mod tidy -diff
git diff --check
```

Commit:

```bash
git add examples/identity/integration_test.go README.md
git commit -m "test(identity): add production database contracts"
```

### Task 15: Phase Verification, Independent Review, and Status

**Files:**
- Modify: `docs/superpowers/plans/2026-11-24-tenon-authentication-identity.md`
- Modify: `docs/superpowers/plans/2026-11-23-tenon-v0.1-roadmap.md`

**Interfaces:**
- Consumes: completed Phase 4 branch, exact supported toolchains, Apple container or Docker databases, design acceptance criteria, and the complete diff from `main`.
- Produces: fresh verification evidence, independent security/code review with no Critical/Important findings, checked plan steps, and Phase 4 roadmap completion.

- [ ] **Step 1: Run the complete quality gate from a clean worktree**

Run:

```bash
gofmt -w auth transport/gin observability/prometheus examples/identity
go mod tidy
go mod tidy -diff
go test -race ./... -count=1
CGO_ENABLED=0 go test ./... -count=1
go test -tags=integration ./examples/identity -count=1
go vet ./...
test -z "$(gofmt -l .)"
git diff --check
GOTOOLCHAIN=go1.26.0 go test ./... -count=1
GOTOOLCHAIN=go1.27.0 go test ./... -count=1
```

- [x] **Step 2: Verify the security requirements directly**

Inspect source and behavior to confirm:

```text
No JWT method other than EdDSA is accepted.
No Access Token contains email, roles, or permissions.
No password or Refresh Token is normalized, logged, or persisted in plaintext.
No PHC parser performs Argon2id before hard resource-bound validation.
No replay path returns an error from the transaction callback before Family revocation commits.
No disabled user, revoked/expired Family, or removed permission remains effective through an existing Access Token.
No service startup calls migration Up, AutoMigrate, bootstrap, or catalog synchronization.
No built-in limiter claims multi-instance safety or grows without a configured bound.
No HTTP response, log, metric, span, or terminal error reveals secret sentinels or native database text.
No Prometheus label accepts user-controlled identity, session, permission, address, or error values.
```

Use targeted mutation/replay/concurrency behavior tests in addition to `rg`; source scans alone do not prove these properties.

- [x] **Step 3: Request independent whole-branch review**

Provide the reviewer the Phase 3 `main` base SHA, Phase 4 head SHA, this plan, and the authentication design spec. Require findings ordered Critical, Important, Minor with file:line references. Explicitly review cryptographic API use, JWT algorithm confusion, PHC resource exhaustion, refresh concurrency/replay commit semantics, authorization freshness, limiter bounds, schema constraints, secret leakage, and example lifecycle.

Fix every verified Critical/Important finding with a focused RED/GREEN cycle and a separate commit. Record Minor findings and either fix them or document why deferral does not violate the spec. The independent review found no Critical issues; all three Important findings and the PHC parser Minor finding were fixed and committed separately.

- [ ] **Step 4: Re-run every gate after review fixes**

Repeat Step 1 plus the real MySQL/PostgreSQL and SQLite binary workflows. Do not reuse pre-review evidence.

- [ ] **Step 5: Mark Phase 4 complete and commit status**

Only after all gates and review pass, check every completed plan step and add to the roadmap:

```markdown
状态：已完成（`feat/authentication-identity`）
```

Commit:

```bash
git add docs/superpowers/plans/2026-11-24-tenon-authentication-identity.md docs/superpowers/plans/2026-11-23-tenon-v0.1-roadmap.md
git commit -m "docs: complete authentication and identity phase"
```

Task 15 verification record: [2026-11-24-tenon-authentication-identity-task-15-report.md](./2026-11-24-tenon-authentication-identity-task-15-report.md). Phase 4 remains in verification until the exact Go 1.26.0/1.27.0 gates pass and review fixes can be committed.

- [ ] **Step 6: Finish the development branch**

Use `superpowers:finishing-a-development-branch`. Re-run the full test suite on the final committed branch, present local merge / push and PR / keep branch choices, and execute only the user's explicit selection.

## Phase Exit Criteria

- Argon2id passwords have strict PHC/resource bounds, constant-time comparison, Dummy Hash behavior, and verified gradual upgrades.
- Ed25519 JWTs strictly validate algorithm, key ID, issuer, audience, canonical identity Claims, time ordering, size, and key rotation.
- Refresh Tokens are high entropy, stored only as digests, rotate once, and revoke exactly one Family on committed replay detection, including concurrent reuse.
- Multiple Families work independently; current/all logout, user disable, and permission changes immediately affect existing Access Tokens.
- Identity and permission context is immutable, typed, request-scoped, and independent of Gin/GORM in the public core.
- The built-in login limiter is bounded and Race-safe with an explicit single-process support boundary.
- MySQL and PostgreSQL pass the same migrations, session, replay, RBAC, and lifecycle contracts; SQLite passes the default contract with `CGO_ENABLED=0`.
- Explicit migration and bootstrap commands work; server startup performs no schema/catalog/user mutation.
- Logs, metrics, traces, terminal errors, and HTTP responses contain no passwords, Token material, key material, email-existence signals, digests, or native error details.
- Full Race, CGO-free, integration, Vet, formatting, tidy, exact-toolchain, binary workflow, and independent-review gates pass.
