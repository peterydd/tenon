//go:build integration

package identity_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/peterydd/tenon/auth"
	"github.com/peterydd/tenon/auth/limit"
	"github.com/peterydd/tenon/auth/password"
	"github.com/peterydd/tenon/auth/refresh"
	"github.com/peterydd/tenon/auth/token"
	gormdb "github.com/peterydd/tenon/database/gorm"
	"github.com/peterydd/tenon/database/migrate"
	identityhttp "github.com/peterydd/tenon/examples/identity/internal/http"
	"github.com/peterydd/tenon/examples/identity/internal/model"
	"github.com/peterydd/tenon/examples/identity/internal/repository"
	"github.com/peterydd/tenon/examples/identity/internal/service"
	"github.com/peterydd/tenon/examples/identity/migrations"
	gintransport "github.com/peterydd/tenon/transport/gin"
	"github.com/testcontainers/testcontainers-go"
	tcmysql "github.com/testcontainers/testcontainers-go/modules/mysql"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

const (
	identityAdminRoleID = "019b14d8-0000-7000-8000-000000000001"
	usersReadID         = "019b14d8-0000-7000-8000-000000000002"
	usersWriteID        = "019b14d8-0000-7000-8000-000000000003"
	rolesReadID         = "019b14d8-0000-7000-8000-000000000004"
	permissionsReadID   = "019b14d8-0000-7000-8000-000000000005"
)

type integrationDatabase struct {
	database *gormdb.Database
	dialect  migrate.Dialect
	dsn      string
	resetOK  bool
	cleanup  func()
}

type tailBuffer struct {
	mu    sync.Mutex
	data  []byte
	limit int
}

func (b *tailBuffer) Write(value []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.data = append(b.data, value...)
	if len(b.data) > b.limit {
		b.data = append(b.data[:0], b.data[len(b.data)-b.limit:]...)
	}
	return len(value), nil
}

func (b *tailBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return string(b.data)
}

// TestIdentityProductionContracts runs the same observable contract against
// both production SQL dialects. It deliberately skips when no disposable
// database is configured; the report records that limitation rather than
// treating an unavailable runtime as production-dialect coverage.
func TestIdentityProductionContracts(t *testing.T) {
	for _, dialect := range []migrate.Dialect{migrate.DialectMySQL, migrate.DialectPostgres} {
		dialect := dialect
		t.Run(string(dialect), func(t *testing.T) {
			contract := openIntegrationDatabase(t, dialect)
			defer contract.cleanup()
			runIdentityContract(t, contract)
		})
	}
}

func runIdentityContract(t *testing.T, contract integrationDatabase) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	db := contract.database
	if !contract.resetOK {
		t.Fatal("identity integration requires an explicitly disposable database")
	}
	if err := resetIdentityDatabase(ctx, db.GORM()); err != nil {
		t.Fatalf("reset disposable Identity schema: %v", err)
	}
	runner, err := migrate.NewRunner(db.SQL(), contract.dialect, migrations.FS, string(contract.dialect))
	if err != nil {
		t.Fatal(err)
	}
	checker, err := migrate.NewChecker(runner)
	if err != nil {
		t.Fatal(err)
	}
	if err := checker.Check(ctx); err == nil {
		t.Fatal("schema checker accepted missing metadata")
	}
	if err := runner.Up(ctx); err != nil {
		t.Fatal(err)
	}
	if err := checker.Check(ctx); err != nil {
		t.Fatalf("schema checker rejected migrated database: %v", err)
	}
	assertIdentitySchema(t, ctx, db.GORM())

	// An applied migration that is not in the source set must be rejected, and
	// Checker must not mutate that metadata while doing so.
	if err := db.GORM().WithContext(ctx).Exec("INSERT INTO goose_db_version (version_id, is_applied, tstamp) VALUES (?, ?, ?)", 2, true, time.Now().UTC()).Error; err != nil {
		t.Fatal(err)
	}
	if err := checker.Check(ctx); err == nil {
		t.Fatal("schema checker accepted an ahead migration")
	}
	if err := db.GORM().WithContext(ctx).Exec("DELETE FROM goose_db_version WHERE version_id = ?", 2).Error; err != nil {
		t.Fatal(err)
	}

	repo, users, authService, tokenManager, hasher := newIdentityServices(t, db.GORM())
	admin, err := users.BootstrapAdmin(ctx, "Admin@Example.Test", "integration password")
	if err != nil {
		t.Fatalf("bootstrap admin: %v; cause chain: %s", err, integrationErrorCauses(err))
	}
	if admin.Email != "admin@example.test" || len(admin.Roles) != 1 || admin.Roles[0].Key != "admin" {
		t.Fatalf("bootstrap result = %+v", admin)
	}
	if _, err := users.BootstrapAdmin(ctx, "admin@example.test", "different password"); err == nil {
		t.Fatal("bootstrap reset or replaced an existing administrator")
	}
	assertIdentityServerLifecycle(t, contract)
	assertIdentityHTTPContract(t, authService, users, repo, tokenManager)

	// A second account gives the contract independent Families and lets us
	// verify live RBAC and disable behavior without invalidating the bootstrap
	// account used for the all-session revocation check.
	member, err := users.Create(ctx, "Member@Example.Test", "member password")
	if err != nil {
		t.Fatal(err)
	}
	first, err := authService.Login(ctx, " MEMBER@EXAMPLE.TEST ", "member password", "integration")
	if err != nil {
		t.Fatal(err)
	}
	second, err := authService.Login(ctx, "member@example.test", "member password", "integration")
	if err != nil {
		t.Fatal(err)
	}
	if first.RefreshToken == second.RefreshToken || first.AccessToken == second.AccessToken {
		t.Fatal("independent login Families reused credential material")
	}

	firstCredential, err := tokenManager.Verify(ctx, first.AccessToken)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Resolve(ctx, member.ID, firstCredential.SessionID()); err != nil {
		t.Fatalf("initial live resolver failed: %v", err)
	}
	roles, err := users.ListRoles(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(roles) != 1 || roles[0].ID != identityAdminRoleID {
		t.Fatalf("fixed role catalog = %+v", roles)
	}
	if err := users.ReplaceRoles(ctx, member.ID, []string{identityAdminRoleID, identityAdminRoleID}); err != nil {
		t.Fatal(err)
	}
	if err := users.ReplaceRoles(ctx, member.ID, []string{newIdentityID(t)}); err == nil {
		t.Fatal("role replacement accepted a non-existent role id")
	}
	retained, err := users.Get(ctx, member.ID)
	if err != nil || len(retained.Roles) != 1 || retained.Roles[0].ID != identityAdminRoleID {
		t.Fatalf("invalid role replacement changed assignments: user=%+v err=%v", retained, err)
	}
	identity, err := repo.Resolve(ctx, member.ID, firstCredential.SessionID())
	if err != nil || !identity.HasPermission("users.write") {
		t.Fatalf("resolver did not see fresh role permissions: identity=%v err=%v", identity, err)
	}
	if err := users.ReplaceRoles(ctx, member.ID, nil); err != nil {
		t.Fatal(err)
	}
	identity, err = repo.Resolve(ctx, member.ID, firstCredential.SessionID())
	if err != nil || len(identity.Permissions()) != 0 {
		t.Fatalf("resolver retained removed permissions: identity=%v err=%v", identity, err)
	}

	rollbackPair, err := authService.Login(ctx, "member@example.test", "member password", "integration")
	if err != nil {
		t.Fatal(err)
	}
	rollbackDigest, err := refresh.Digest(rollbackPair.RefreshToken)
	if err != nil {
		t.Fatal(err)
	}
	rollbackChild := service.RefreshInput{ID: newIdentityID(t), CreatedAt: time.Now().UTC().Truncate(time.Second)}
	childToken, err := refresh.Generate()
	if err != nil {
		t.Fatal(err)
	}
	rollbackChild.Digest = childToken.Digest
	if _, err := repo.RotateRefresh(ctx, rollbackDigest, rollbackChild, time.Now().UTC().Truncate(time.Second), func(string, string) error {
		return errors.New("prepare callback failed")
	}); err == nil {
		t.Fatal("rotation callback failure was accepted")
	}
	if _, err := authService.Refresh(ctx, rollbackPair.RefreshToken); err != nil {
		t.Fatalf("callback failure consumed refresh token: %v", err)
	}
	rollbackCredential, err := tokenManager.Verify(ctx, rollbackPair.AccessToken)
	if err != nil {
		t.Fatal(err)
	}
	if err := authService.Logout(ctx, rollbackPair.RefreshToken); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Resolve(ctx, member.ID, rollbackCredential.SessionID()); err == nil {
		t.Fatal("current-session logout left Family resolvable")
	}

	// Two repository instances model separate server processes. Database row
	// locks must allow exactly one rotation to commit and then revoke the Family
	// when the other process observes the replay.
	repo2, err := repository.New(db.GORM())
	if err != nil {
		t.Fatal(err)
	}
	limiter2, err := limit.NewMemory(limit.Config{CombinationLimit: 100, SourceLimit: 100, Window: time.Minute, MaxEntries: 1000})
	if err != nil {
		t.Fatal(err)
	}
	authService2, err := service.NewAuthService(repo2, hasher, tokenManager, limiter2, auth.NopRecorder{}, service.AuthConfig{FamilyTTL: 24 * time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	type refreshResult struct {
		pair service.TokenPair
		err  error
	}
	results := make(chan refreshResult, 2)
	start := make(chan struct{})
	var group sync.WaitGroup
	group.Add(2)
	for i := 0; i < 2; i++ {
		go func() {
			defer group.Done()
			<-start
			service := authService
			if i == 1 {
				service = authService2
			}
			pair, rotateErr := service.Refresh(ctx, first.RefreshToken)
			results <- refreshResult{pair: pair, err: rotateErr}
		}()
	}
	close(start)
	group.Wait()
	close(results)
	var rotated, replayed int
	var rotatedPair service.TokenPair
	for result := range results {
		if result.err == nil {
			rotated++
			rotatedPair = result.pair
		} else {
			replayed++
		}
	}
	if rotated != 1 || replayed != 1 {
		t.Fatalf("concurrent rotation outcomes rotated=%d replayed=%d", rotated, replayed)
	}
	if _, err := repo.Resolve(ctx, member.ID, firstCredential.SessionID()); err == nil {
		t.Fatal("replayed Family remained resolvable")
	}
	rotatedCredential, err := tokenManager.Verify(ctx, rotatedPair.AccessToken)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Resolve(ctx, member.ID, rotatedCredential.SessionID()); err == nil {
		t.Fatal("credential issued before replay remained usable")
	}
	secondCredential, err := tokenManager.Verify(ctx, second.AccessToken)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Resolve(ctx, member.ID, secondCredential.SessionID()); err != nil {
		t.Fatalf("replay revoked an independent Family: %v", err)
	}

	if err := users.Disable(ctx, member.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Resolve(ctx, member.ID, secondCredential.SessionID()); err == nil {
		t.Fatal("disabled user remained resolvable")
	}

	adminFirst, err := authService.Login(ctx, "admin@example.test", "integration password", "integration")
	if err != nil {
		t.Fatal(err)
	}
	adminSecond, err := authService.Login(ctx, "admin@example.test", "integration password", "integration")
	if err != nil {
		t.Fatal(err)
	}
	adminFirstCredential, err := tokenManager.Verify(ctx, adminFirst.AccessToken)
	if err != nil {
		t.Fatal(err)
	}
	adminSecondCredential, err := tokenManager.Verify(ctx, adminSecond.AccessToken)
	if err != nil {
		t.Fatal(err)
	}
	if err := authService.LogoutAll(ctx, admin.ID); err != nil {
		t.Fatal(err)
	}
	for _, sessionID := range []string{adminFirstCredential.SessionID(), adminSecondCredential.SessionID()} {
		if _, err := repo.Resolve(ctx, admin.ID, sessionID); err == nil {
			t.Fatalf("logout-all left session %s live", sessionID)
		}
	}

	// Purge removes both expired Families and their child rows.
	expiredFamilyID := newIdentityID(t)
	expiredTokenID := newIdentityID(t)
	old := time.Now().UTC().Add(-2 * time.Hour)
	gormHandle := db.GORM().WithContext(ctx)
	if err := gormHandle.Create(&model.TokenFamily{ID: expiredFamilyID, UserID: admin.ID, ExpiresAt: old, CreatedAt: old}).Error; err != nil {
		t.Fatal(err)
	}
	digest := make([]byte, 32)
	digest[0] = 91
	if err := gormHandle.Create(&model.RefreshToken{ID: expiredTokenID, FamilyID: expiredFamilyID, TokenDigest: digest, ExpiresAt: old, CreatedAt: old}).Error; err != nil {
		t.Fatal(err)
	}
	deleted, err := repo.PurgeExpired(ctx, time.Now().UTC().Add(-time.Hour))
	if err != nil || deleted < 1 {
		t.Fatalf("purge expired deleted=%d err=%v", deleted, err)
	}
	var tokenRows int64
	if err := gormHandle.Model(&model.RefreshToken{}).Where("id = ?", expiredTokenID).Count(&tokenRows).Error; err != nil || tokenRows != 0 {
		t.Fatalf("expired child rows=%d err=%v", tokenRows, err)
	}

	assertIdentityConstraints(t, ctx, gormHandle)
	if err := runner.DownTo(ctx, 0); err != nil {
		t.Fatal(err)
	}
	if err := checker.Check(ctx); err == nil {
		t.Fatal("schema checker accepted rolled-back schema")
	}
	assertIdentityTablesAbsent(t, ctx, gormHandle, contract.dialect)
}

func integrationErrorCauses(err error) string {
	var causes []string
	for depth := 0; err != nil && depth < 12; depth++ {
		causes = append(causes, fmt.Sprintf("%T: %v", err, err))
		err = errors.Unwrap(err)
	}
	return strings.Join(causes, " <- ")
}

func resetIdentityDatabase(ctx context.Context, db *gorm.DB) error {
	if ctx == nil || db == nil {
		return errors.New("identity integration reset dependencies are required")
	}
	for _, table := range []string{"refresh_tokens", "token_families", "role_permissions", "user_roles", "permissions", "roles", "users", "goose_db_version"} {
		migrator := db.WithContext(ctx).Migrator()
		if migrator.HasTable(table) {
			if err := migrator.DropTable(table); err != nil {
				return fmt.Errorf("drop Identity table %s: %w", table, err)
			}
		}
	}
	return nil
}

func assertIdentityServerLifecycle(t *testing.T, contract integrationDatabase) {
	t.Helper()
	if contract.dsn == "" {
		t.Skip("server lifecycle contract requires a connection string from the disposable database harness")
	}
	root, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	root = filepath.Clean(filepath.Join(root, "../.."))
	buildCtx, buildCancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer buildCancel()
	binary := filepath.Join(t.TempDir(), "tenon-identity-server")
	build := exec.CommandContext(buildCtx, "go", "build", "-o", binary, "./examples/identity/server")
	build.Dir = root
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build identity server: %v", err)
	} else if len(output) != 0 {
		t.Logf("identity server build output: %s", strings.TrimSpace(string(output)))
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skipf("server lifecycle listener unavailable: %v", err)
	}
	address := listener.Addr().String()
	_ = listener.Close()
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	publicEncoded, err := json.Marshal(map[string]string{"integration": base64.StdEncoding.EncodeToString(publicKey)})
	if err != nil {
		t.Fatal(err)
	}
	env := append([]string{}, os.Environ()...)
	env = append(env,
		"TENON_DATABASE_DIALECT="+string(contract.dialect),
		"TENON_DATABASE_DSN="+contract.dsn,
		"TENON_AUTH_ISSUER=tenon-integration",
		"TENON_AUTH_AUDIENCE=tenon-integration",
		"TENON_AUTH_ACTIVE_KID=integration",
		"TENON_AUTH_PRIVATE_KEY_BASE64="+base64.StdEncoding.EncodeToString(privateKey),
		"TENON_AUTH_PUBLIC_KEYS_JSON="+string(publicEncoded),
		"TENON_HTTP_ADDR="+address,
		"TENON_HTTP_SHUTDOWN_TIMEOUT=5s",
	)
	command := exec.Command(binary)
	command.Dir = root
	command.Env = env
	stdout, stderr := &tailBuffer{limit: 8 << 10}, &tailBuffer{limit: 8 << 10}
	command.Stdout = stdout
	command.Stderr = stderr
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	waitDone := make(chan struct{})
	var waitErr error
	go func() {
		waitErr = command.Wait()
		close(waitDone)
	}()
	t.Cleanup(func() {
		if command.Process != nil {
			_ = command.Process.Kill()
		}
		select {
		case <-waitDone:
		case <-time.After(2 * time.Second):
		}
	})
	baseURL := "http://" + address
	client := &http.Client{Timeout: 2 * time.Second}
	deadline := time.Now().Add(30 * time.Second)
	ready := false
	for time.Now().Before(deadline) {
		response, requestErr := client.Get(baseURL + "/readyz")
		if requestErr == nil {
			drainAndCloseResponse(t, response)
			if response.StatusCode == http.StatusOK {
				ready = true
				break
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !ready {
		_ = command.Process.Kill()
		select {
		case <-waitDone:
			t.Fatalf("identity server readiness timeout (exit=%v); output: %s", waitErr, boundedProcessOutput(stdout, stderr))
		case <-time.After(2 * time.Second):
			t.Fatal("identity server readiness timeout; child did not exit within 2s, output unavailable")
		}
	}
	response, err := client.Get(baseURL + "/livez")
	if err != nil || response.StatusCode != http.StatusOK {
		if response != nil {
			drainAndCloseResponse(t, response)
		}
		t.Fatalf("identity server did not become live: status=%v err=%v", responseStatus(response), err)
	}
	drainAndCloseResponse(t, response)
	for _, path := range []string{"/readyz", "/metrics"} {
		response, err := client.Get(baseURL + path)
		if err != nil || response.StatusCode != http.StatusOK {
			if response != nil {
				drainAndCloseResponse(t, response)
			}
			t.Fatalf("identity server %s status=%v err=%v", path, responseStatus(response), err)
		}
		drainAndCloseResponse(t, response)
	}
	if err := command.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	select {
	case <-waitDone:
		if waitErr != nil {
			t.Fatalf("identity server SIGTERM exit: %v; output: %s", waitErr, boundedProcessOutput(stdout, stderr))
		}
	case <-time.After(10 * time.Second):
		t.Fatal("identity server did not shut down after SIGTERM")
	}
}

func drainAndCloseResponse(t *testing.T, response *http.Response) {
	t.Helper()
	if response == nil || response.Body == nil {
		return
	}
	if _, err := io.Copy(io.Discard, response.Body); err != nil {
		t.Errorf("read HTTP response body: %v", err)
	}
	if err := response.Body.Close(); err != nil {
		t.Errorf("close HTTP response body: %v", err)
	}
}

func responseStatus(response *http.Response) any {
	if response == nil {
		return "none"
	}
	return response.StatusCode
}

func boundedProcessOutput(stdout, stderr *tailBuffer) string {
	const maxOutput = 4096
	combined := stdout.String() + stderr.String()
	if len(combined) > maxOutput {
		combined = combined[len(combined)-maxOutput:]
	}
	return combined
}

func assertIdentityHTTPContract(t *testing.T, authService *service.AuthService, users *service.UserService, repo *repository.Repository, tokenManager *token.Manager) {
	t.Helper()
	middleware, err := gintransport.NewAuthMiddleware(tokenManager, repo)
	if err != nil {
		t.Fatal(err)
	}
	handler, err := identityhttp.New(authService, users, middleware)
	if err != nil {
		t.Fatal(err)
	}
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(gintransport.ErrorHandler())
	if err := handler.RegisterRoutes(router); err != nil {
		t.Fatal(err)
	}
	loginBody := bytes.NewBufferString(`{"email":"admin@example.test","password":"integration password"}`)
	loginRequest := httptest.NewRequest(http.MethodPost, "/v1/auth/login", loginBody)
	loginRequest.Header.Set("Content-Type", "application/json")
	loginResponse := httptest.NewRecorder()
	router.ServeHTTP(loginResponse, loginRequest)
	if loginResponse.Code != http.StatusOK || loginResponse.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("JSON login status=%d cache-control=%q body=%s", loginResponse.Code, loginResponse.Header().Get("Cache-Control"), loginResponse.Body.String())
	}
	if strings.Contains(loginResponse.Body.String(), "integration password") || strings.Contains(loginResponse.Body.String(), "admin@example.test") {
		t.Fatalf("JSON login leaked credential or email: %s", loginResponse.Body.String())
	}
	var loginPayload struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.Unmarshal(loginResponse.Body.Bytes(), &loginPayload); err != nil || loginPayload.AccessToken == "" {
		t.Fatalf("JSON login payload=%s err=%v", loginResponse.Body.String(), err)
	}
	usersRequest := httptest.NewRequest(http.MethodGet, "/v1/users", nil)
	usersRequest.Header.Set("Accept", "application/json")
	usersRequest.Header.Set("Authorization", "Bearer "+loginPayload.AccessToken)
	usersResponse := httptest.NewRecorder()
	router.ServeHTTP(usersResponse, usersRequest)
	if usersResponse.Code != http.StatusOK {
		t.Fatalf("authorized users status=%d body=%s", usersResponse.Code, usersResponse.Body.String())
	}

	unauthenticated := httptest.NewRecorder()
	router.ServeHTTP(unauthenticated, httptest.NewRequest(http.MethodGet, "/v1/users", nil))
	if unauthenticated.Code != http.StatusUnauthorized || unauthenticated.Header().Get("WWW-Authenticate") != "Bearer" || !strings.Contains(unauthenticated.Body.String(), "unauthenticated") {
		t.Fatalf("unauthenticated response status=%d challenge=%q body=%s", unauthenticated.Code, unauthenticated.Header().Get("WWW-Authenticate"), unauthenticated.Body.String())
	}
	if strings.Contains(unauthenticated.Body.String(), "integration password") || strings.Contains(unauthenticated.Body.String(), "admin@example.test") {
		t.Fatalf("unauthenticated response leaked secrets: %s", unauthenticated.Body.String())
	}

	member, err := users.Create(context.Background(), "read-only@example.test", "read-only password")
	if err != nil {
		t.Fatal(err)
	}
	memberPair, err := authService.Login(context.Background(), member.Email, "read-only password", "http-contract")
	if err != nil {
		t.Fatal(err)
	}
	deniedRequest := httptest.NewRequest(http.MethodGet, "/v1/users", nil)
	deniedRequest.Header.Set("Accept", "application/json")
	deniedRequest.Header.Set("Authorization", "Bearer "+memberPair.AccessToken)
	deniedResponse := httptest.NewRecorder()
	router.ServeHTTP(deniedResponse, deniedRequest)
	if deniedResponse.Code != http.StatusForbidden || strings.Contains(deniedResponse.Header().Get("WWW-Authenticate"), "Bearer") || !strings.Contains(deniedResponse.Body.String(), "permission_denied") {
		t.Fatalf("permission denial status=%d challenge=%q body=%s", deniedResponse.Code, deniedResponse.Header().Get("WWW-Authenticate"), deniedResponse.Body.String())
	}
	if err := users.Disable(context.Background(), member.ID); err != nil {
		t.Fatal(err)
	}
	disabledRequest := httptest.NewRequest(http.MethodGet, "/v1/users", nil)
	disabledRequest.Header.Set("Accept", "application/json")
	disabledRequest.Header.Set("Authorization", "Bearer "+memberPair.AccessToken)
	disabledResponse := httptest.NewRecorder()
	router.ServeHTTP(disabledResponse, disabledRequest)
	if disabledResponse.Code != http.StatusUnauthorized || disabledResponse.Header().Get("WWW-Authenticate") != "Bearer" {
		t.Fatalf("disabled user response status=%d challenge=%q body=%s", disabledResponse.Code, disabledResponse.Header().Get("WWW-Authenticate"), disabledResponse.Body.String())
	}

	invalidLoginRequest := func() *http.Request {
		request := httptest.NewRequest(http.MethodPost, "/v1/auth/login", bytes.NewBufferString(`{"email":"admin@example.test","password":"wrong integration password"}`))
		request.Header.Set("Content-Type", "application/json")
		return request
	}
	invalidLogin := httptest.NewRecorder()
	router.ServeHTTP(invalidLogin, invalidLoginRequest())
	if invalidLogin.Code != http.StatusUnauthorized || invalidLogin.Header().Get("WWW-Authenticate") != "Bearer" || invalidLogin.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("invalid login status=%d challenge=%q cache-control=%q", invalidLogin.Code, invalidLogin.Header().Get("WWW-Authenticate"), invalidLogin.Header().Get("Cache-Control"))
	}
	if strings.Contains(invalidLogin.Body.String(), "admin@example.test") || strings.Contains(invalidLogin.Body.String(), "wrong integration password") {
		t.Fatalf("invalid login leaked credentials: %s", invalidLogin.Body.String())
	}
	var limited *httptest.ResponseRecorder
	for i := 0; i < 105; i++ {
		limited = httptest.NewRecorder()
		router.ServeHTTP(limited, invalidLoginRequest())
		if limited.Code == http.StatusTooManyRequests {
			break
		}
	}
	if limited == nil || limited.Code != http.StatusTooManyRequests || limited.Header().Get("Retry-After") == "" || limited.Header().Get("Cache-Control") != "no-store" {
		if limited == nil {
			t.Fatal("rate-limit response was not produced")
		}
		t.Fatalf("rate-limit status=%d retry-after=%q cache-control=%q body=%s", limited.Code, limited.Header().Get("Retry-After"), limited.Header().Get("Cache-Control"), limited.Body.String())
	}
	if strings.Contains(limited.Body.String(), "admin@example.test") || strings.Contains(limited.Body.String(), "wrong integration password") {
		t.Fatalf("rate-limit response leaked credentials: %s", limited.Body.String())
	}
	badRefreshRequest := httptest.NewRequest(http.MethodPost, "/v1/auth/refresh", bytes.NewBufferString(`{"refresh_token":"invalid"}`))
	badRefreshRequest.Header.Set("Content-Type", "application/json")
	badRefreshResponse := httptest.NewRecorder()
	router.ServeHTTP(badRefreshResponse, badRefreshRequest)
	if badRefreshResponse.Code != http.StatusUnauthorized || badRefreshResponse.Header().Get("WWW-Authenticate") != "Bearer" || badRefreshResponse.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("invalid refresh status=%d challenge=%q cache-control=%q body=%s", badRefreshResponse.Code, badRefreshResponse.Header().Get("WWW-Authenticate"), badRefreshResponse.Header().Get("Cache-Control"), badRefreshResponse.Body.String())
	}
	if strings.Contains(badRefreshResponse.Body.String(), "invalid\"") || strings.Contains(badRefreshResponse.Body.String(), "admin@example.test") {
		t.Fatalf("invalid refresh leaked token/email: %s", badRefreshResponse.Body.String())
	}

	refreshBody := bytes.NewBufferString(`{"refresh_token":"` + loginPayloadRefresh(loginResponse.Body.Bytes()) + `"}`)
	refreshRequest := httptest.NewRequest(http.MethodPost, "/v1/auth/refresh", refreshBody)
	refreshRequest.Header.Set("Content-Type", "application/json")
	refreshResponse := httptest.NewRecorder()
	router.ServeHTTP(refreshResponse, refreshRequest)
	if refreshResponse.Code != http.StatusOK || refreshResponse.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("JSON refresh status=%d cache-control=%q body=%s", refreshResponse.Code, refreshResponse.Header().Get("Cache-Control"), refreshResponse.Body.String())
	}
	var refreshPayload struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.Unmarshal(refreshResponse.Body.Bytes(), &refreshPayload); err != nil || refreshPayload.AccessToken == "" {
		t.Fatalf("JSON refresh payload=%s err=%v", refreshResponse.Body.String(), err)
	}
	logoutBody := bytes.NewBufferString(`{"refresh_token":"` + loginPayloadRefresh(refreshResponse.Body.Bytes()) + `"}`)
	logoutRequest := httptest.NewRequest(http.MethodPost, "/v1/auth/logout", logoutBody)
	logoutRequest.Header.Set("Content-Type", "application/json")
	logoutResponse := httptest.NewRecorder()
	router.ServeHTTP(logoutResponse, logoutRequest)
	if logoutResponse.Code != http.StatusNoContent || logoutResponse.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("JSON logout status=%d cache-control=%q body=%s", logoutResponse.Code, logoutResponse.Header().Get("Cache-Control"), logoutResponse.Body.String())
	}
	postLogoutRequest := httptest.NewRequest(http.MethodGet, "/v1/users", nil)
	postLogoutRequest.Header.Set("Accept", "application/json")
	postLogoutRequest.Header.Set("Authorization", "Bearer "+refreshPayload.AccessToken)
	postLogoutResponse := httptest.NewRecorder()
	router.ServeHTTP(postLogoutResponse, postLogoutRequest)
	if postLogoutResponse.Code != http.StatusUnauthorized || postLogoutResponse.Header().Get("WWW-Authenticate") != "Bearer" {
		t.Fatalf("revoked credential status=%d challenge=%q", postLogoutResponse.Code, postLogoutResponse.Header().Get("WWW-Authenticate"))
	}
}

func loginPayloadRefresh(body []byte) string {
	var payload struct {
		RefreshToken string `json:"refresh_token"`
	}
	_ = json.Unmarshal(body, &payload)
	return payload.RefreshToken
}

func newIdentityServices(t *testing.T, gormDB *gorm.DB) (*repository.Repository, *service.UserService, *service.AuthService, *token.Manager, *password.Hasher) {
	t.Helper()
	repo, err := repository.New(gormDB)
	if err != nil {
		t.Fatal(err)
	}
	hasher, err := password.New(password.Config{Memory: 8192, Iterations: 1, Parallelism: 1, SaltLength: 16, KeyLength: 16})
	if err != nil {
		t.Fatal(err)
	}
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	clock := func() time.Time { return now }
	tokens, err := token.New(token.Config{Issuer: "tenon-integration", Audiences: []string{"tenon-integration"}, ActiveKeyID: "integration", PrivateKey: privateKey, PublicKeys: map[string]ed25519.PublicKey{"integration": publicKey}, TTL: 15 * time.Minute, Leeway: time.Second}, token.WithClock(clock))
	if err != nil {
		t.Fatal(err)
	}
	limiter, err := limit.NewMemory(limit.Config{CombinationLimit: 100, SourceLimit: 100, Window: time.Minute, MaxEntries: 1000})
	if err != nil {
		t.Fatal(err)
	}
	users, err := service.NewUserService(repo, hasher, auth.NopRecorder{}, service.WithUserClock(clock))
	if err != nil {
		t.Fatal(err)
	}
	authService, err := service.NewAuthService(repo, hasher, tokens, limiter, auth.NopRecorder{}, service.AuthConfig{FamilyTTL: 24 * time.Hour}, service.WithAuthClock(clock))
	if err != nil {
		t.Fatal(err)
	}
	return repo, users, authService, tokens, hasher
}

func assertIdentitySchema(t *testing.T, ctx context.Context, db *gorm.DB) {
	t.Helper()
	for _, table := range []string{"users", "roles", "permissions", "user_roles", "role_permissions", "token_families", "refresh_tokens"} {
		var count int64
		if err := db.WithContext(ctx).Raw("SELECT COUNT(*) FROM information_schema.tables WHERE table_schema = DATABASE() AND table_name = ?", table).Scan(&count).Error; err != nil {
			// PostgreSQL has no DATABASE(); retry with its current schema query.
			if err := db.WithContext(ctx).Raw("SELECT COUNT(*) FROM information_schema.tables WHERE table_schema = current_schema() AND table_name = ?", table).Scan(&count).Error; err != nil {
				t.Fatal(err)
			}
		}
		if count != 1 {
			t.Fatalf("table %s count=%d", table, count)
		}
	}
	var roleCount, permissionCount, pairCount, userCount int64
	if err := db.WithContext(ctx).Table("roles").Where("id = ? AND `key` = ?", identityAdminRoleID, "admin").Count(&roleCount).Error; err != nil {
		// PostgreSQL uses an unquoted key identifier.
		if err := db.WithContext(ctx).Table("roles").Where("id = ? AND key = ?", identityAdminRoleID, "admin").Count(&roleCount).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := db.WithContext(ctx).Table("permissions").Count(&permissionCount).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.WithContext(ctx).Table("role_permissions").Where("role_id = ?", identityAdminRoleID).Count(&pairCount).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.WithContext(ctx).Table("users").Count(&userCount).Error; err != nil {
		t.Fatal(err)
	}
	if roleCount != 1 || permissionCount != 4 || pairCount != 4 || userCount != 0 {
		t.Fatalf("catalog counts role=%d permissions=%d pairs=%d users=%d", roleCount, permissionCount, pairCount, userCount)
	}
	roleKeyColumn := "`key`"
	if db.Dialector.Name() == "postgres" {
		roleKeyColumn = "key"
	}
	var roleID string
	if err := db.WithContext(ctx).Raw("SELECT id FROM roles WHERE "+roleKeyColumn+" = ?", "admin").Scan(&roleID).Error; err != nil || roleID != identityAdminRoleID {
		t.Fatalf("admin role id=%s err=%v", roleID, err)
	}
	var seeds []struct {
		ID  string `gorm:"column:id"`
		Key string `gorm:"column:permission_key"`
	}
	if err := db.WithContext(ctx).Raw("SELECT id, " + roleKeyColumn + " AS permission_key FROM permissions ORDER BY id").Scan(&seeds).Error; err != nil {
		t.Fatal(err)
	}
	wantSeeds := []struct{ id, key string }{
		{usersReadID, "users.read"}, {usersWriteID, "users.write"}, {rolesReadID, "roles.read"}, {permissionsReadID, "permissions.read"},
	}
	if len(seeds) != len(wantSeeds) {
		t.Fatalf("permission seeds=%+v", seeds)
	}
	for i, seed := range seeds {
		if seed.ID != wantSeeds[i].id || seed.Key != wantSeeds[i].key {
			t.Fatalf("permission seed[%d]=%+v want id=%s key=%s", i, seed, wantSeeds[i].id, wantSeeds[i].key)
		}
		var pairCount int64
		if err := db.WithContext(ctx).Table("role_permissions").Where("role_id = ? AND permission_id = ?", identityAdminRoleID, seed.ID).Count(&pairCount).Error; err != nil || pairCount != 1 {
			t.Fatalf("admin seed pair for %s count=%d err=%v", seed.Key, pairCount, err)
		}
	}
	type columnContract struct {
		Table  string
		Name   string
		Type   string
		Native string
		Size   int64
	}
	var columns []struct {
		Table  string `gorm:"column:table_name"`
		Name   string `gorm:"column:column_name"`
		Type   string `gorm:"column:data_type"`
		Native string `gorm:"column:column_type"`
		Size   *int64 `gorm:"column:character_maximum_length"`
	}
	query := "SELECT table_name, column_name, data_type, column_type, character_maximum_length FROM information_schema.columns WHERE table_schema = DATABASE() AND ((table_name = 'users' AND column_name = 'id') OR (table_name = 'refresh_tokens' AND column_name = 'token_digest'))"
	if db.Dialector.Name() == "postgres" {
		query = "SELECT table_name, column_name, data_type, udt_name AS column_type, character_maximum_length FROM information_schema.columns WHERE table_schema = current_schema() AND ((table_name = 'users' AND column_name = 'id') OR (table_name = 'refresh_tokens' AND column_name = 'token_digest'))"
	}
	if err := db.WithContext(ctx).Raw(query).Scan(&columns).Error; err != nil {
		t.Fatal(err)
	}
	gotColumns := make(map[string]columnContract, len(columns))
	for _, column := range columns {
		contract := columnContract{Table: column.Table, Name: column.Name, Type: strings.ToLower(column.Type), Native: strings.ToLower(column.Native)}
		if column.Size != nil {
			contract.Size = *column.Size
		}
		gotColumns[column.Table+"."+column.Name] = contract
	}
	wantIDType, wantDigestType := "char(36)", "binary(32)"
	if db.Dialector.Name() == "postgres" {
		wantIDType, wantDigestType = "varchar", "bytea"
	}
	if id := gotColumns["users.id"]; id.Native != wantIDType || (db.Dialector.Name() == "postgres" && id.Size != 36) {
		t.Fatalf("users.id native type=%+v", id)
	}
	if digest := gotColumns["refresh_tokens.token_digest"]; digest.Native != wantDigestType {
		t.Fatalf("refresh_tokens.token_digest native type=%+v", digest)
	}
}

func assertIdentityConstraints(t *testing.T, ctx context.Context, db *gorm.DB) {
	t.Helper()
	u1, u2 := newIdentityID(t), newIdentityID(t)
	if err := db.WithContext(ctx).Create(&model.User{ID: u1, Email: "constraint@example.test", PasswordHash: "hash", Status: "active", CreatedAt: time.Now(), UpdatedAt: time.Now()}).Error; err != nil {
		t.Fatal(err)
	}
	checks := []struct {
		name string
		row  any
	}{
		{name: "duplicate email", row: &model.User{ID: u2, Email: "constraint@example.test", PasswordHash: "hash", Status: "active", CreatedAt: time.Now(), UpdatedAt: time.Now()}},
		{name: "invalid status", row: &model.User{ID: newIdentityID(t), Email: "invalid-status@example.test", PasswordHash: "hash", Status: "pending", CreatedAt: time.Now(), UpdatedAt: time.Now()}},
	}
	for _, check := range checks {
		t.Run(check.name, func(t *testing.T) {
			if err := db.WithContext(ctx).Create(check.row).Error; err == nil {
				t.Fatal("constraint accepted invalid row")
			}
		})
	}
	if err := db.WithContext(ctx).Create(&model.TokenFamily{ID: newIdentityID(t), UserID: newIdentityID(t), ExpiresAt: time.Now().Add(time.Hour), CreatedAt: time.Now()}).Error; err == nil {
		t.Fatal("foreign key accepted missing user")
	}
	if err := db.WithContext(ctx).Create(&model.UserRole{UserID: u1, RoleID: newIdentityID(t)}).Error; err == nil {
		t.Fatal("user_roles foreign key accepted missing role")
	}
	if err := db.WithContext(ctx).Create(&model.UserRole{UserID: newIdentityID(t), RoleID: identityAdminRoleID}).Error; err == nil {
		t.Fatal("user_roles foreign key accepted missing user")
	}
	if err := db.WithContext(ctx).Create(&model.RolePermission{RoleID: newIdentityID(t), PermissionID: usersReadID}).Error; err == nil {
		t.Fatal("role_permissions foreign key accepted missing role")
	}
	if err := db.WithContext(ctx).Create(&model.RolePermission{RoleID: identityAdminRoleID, PermissionID: newIdentityID(t)}).Error; err == nil {
		t.Fatal("role_permissions foreign key accepted missing permission")
	}
	roleID, permissionID := newIdentityID(t), newIdentityID(t)
	if err := db.WithContext(ctx).Create(&model.Role{ID: roleID, Key: "constraint", Name: "Constraint", Description: "constraint", CreatedAt: time.Now(), UpdatedAt: time.Now()}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.WithContext(ctx).Create(&model.Permission{ID: permissionID, Key: "constraint.read", Description: "constraint", CreatedAt: time.Now(), UpdatedAt: time.Now()}).Error; err != nil {
		t.Fatal(err)
	}
	for _, row := range []any{
		&model.Role{ID: newIdentityID(t), Key: "constraint", Name: "Duplicate", Description: "duplicate", CreatedAt: time.Now(), UpdatedAt: time.Now()},
		&model.Permission{ID: newIdentityID(t), Key: "constraint.read", Description: "duplicate", CreatedAt: time.Now(), UpdatedAt: time.Now()},
	} {
		if err := db.WithContext(ctx).Create(row).Error; err == nil {
			t.Fatal("catalog key uniqueness constraint accepted duplicate")
		}
	}
	if err := db.WithContext(ctx).Create(&model.UserRole{UserID: u1, RoleID: roleID}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.WithContext(ctx).Create(&model.RolePermission{RoleID: roleID, PermissionID: permissionID}).Error; err != nil {
		t.Fatal(err)
	}
	for _, row := range []any{
		&model.UserRole{UserID: u1, RoleID: roleID},
		&model.RolePermission{RoleID: roleID, PermissionID: permissionID},
	} {
		if err := db.WithContext(ctx).Create(row).Error; err == nil {
			t.Fatal("join primary-key uniqueness constraint accepted duplicate")
		}
	}
	familyID := newIdentityID(t)
	if err := db.WithContext(ctx).Create(&model.TokenFamily{ID: familyID, UserID: u1, ExpiresAt: time.Now().Add(time.Hour), CreatedAt: time.Now()}).Error; err != nil {
		t.Fatal(err)
	}
	digest := make([]byte, 32)
	digest[0] = 17
	rootID, childID := newIdentityID(t), newIdentityID(t)
	if err := db.WithContext(ctx).Create(&model.RefreshToken{ID: rootID, FamilyID: familyID, TokenDigest: digest, ExpiresAt: time.Now().Add(time.Hour), CreatedAt: time.Now()}).Error; err != nil {
		t.Fatal(err)
	}
	parent := rootID
	childDigest := make([]byte, 32)
	childDigest[0] = 18
	if err := db.WithContext(ctx).Create(&model.RefreshToken{ID: childID, FamilyID: familyID, ParentID: &parent, TokenDigest: childDigest, ExpiresAt: time.Now().Add(time.Hour), CreatedAt: time.Now()}).Error; err != nil {
		t.Fatal(err)
	}
	for _, row := range []any{
		&model.RefreshToken{ID: newIdentityID(t), FamilyID: familyID, TokenDigest: digest, ExpiresAt: time.Now().Add(time.Hour), CreatedAt: time.Now()},
		&model.RefreshToken{ID: newIdentityID(t), FamilyID: familyID, ParentID: &parent, TokenDigest: childDigest, ExpiresAt: time.Now().Add(time.Hour), CreatedAt: time.Now()},
		&model.RefreshToken{ID: newIdentityID(t), FamilyID: newIdentityID(t), TokenDigest: []byte(strings.Repeat("x", 32)), ExpiresAt: time.Now().Add(time.Hour), CreatedAt: time.Now()},
		&model.RefreshToken{ID: newIdentityID(t), FamilyID: familyID, ParentID: ptrString(newIdentityID(t)), TokenDigest: []byte(strings.Repeat("y", 32)), ExpiresAt: time.Now().Add(time.Hour), CreatedAt: time.Now()},
	} {
		if err := db.WithContext(ctx).Create(row).Error; err == nil {
			t.Fatal("refresh token foreign key or uniqueness constraint accepted invalid row")
		}
	}
}

func ptrString(value string) *string { return &value }

func assertIdentityTablesAbsent(t *testing.T, ctx context.Context, db *gorm.DB, dialect migrate.Dialect) {
	t.Helper()
	for _, table := range []string{"users", "roles", "permissions", "user_roles", "role_permissions", "token_families", "refresh_tokens"} {
		var count int64
		query := "SELECT COUNT(*) FROM information_schema.tables WHERE table_schema = DATABASE() AND table_name = ?"
		if dialect == migrate.DialectPostgres {
			query = "SELECT COUNT(*) FROM information_schema.tables WHERE table_schema = current_schema() AND table_name = ?"
		}
		if err := db.WithContext(ctx).Raw(query, table).Scan(&count).Error; err != nil {
			t.Fatal(err)
		}
		if count != 0 {
			t.Fatalf("table %s remains after DownTo(0)", table)
		}
	}
}

func newIdentityID(t *testing.T) string {
	t.Helper()
	id, err := uuid.NewV7()
	if err != nil {
		t.Fatal(err)
	}
	return id.String()
}

func openIntegrationDatabase(t *testing.T, dialect migrate.Dialect) integrationDatabase {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	var dialector gorm.Dialector
	var dsn string
	var cleanup func()
	resetOK := false
	switch dialect {
	case migrate.DialectMySQL:
		if envDSN := os.Getenv("TENON_TEST_MYSQL_DSN"); envDSN != "" {
			if os.Getenv("TENON_TEST_RESET_DB") != "1" {
				t.Skip("external MySQL DSN requires TENON_TEST_RESET_DB=1 and a disposable database")
			}
			resetOK = true
			dsn = envDSN
			dialector = mysql.New(mysql.Config{DSN: dsn, SkipInitializeWithVersion: true})
			cleanup = func() {}
		} else {
			var container *tcmysql.MySQLContainer
			var err error
			if dockerAvailable() {
				container, err = tcmysql.Run(ctx, "mysql:8.4", tcmysql.WithDatabase("tenon"), tcmysql.WithUsername("tenon"), tcmysql.WithPassword("tenon"))
			}
			if err == nil && container != nil {
				containerDSN, dsnErr := container.ConnectionString(ctx, "parseTime=true")
				if dsnErr != nil {
					t.Fatal(dsnErr)
				}
				dsn = containerDSN
				dialector = mysql.New(mysql.Config{DSN: dsn, SkipInitializeWithVersion: true})
				resetOK = true
				cleanup = func() { testcontainers.CleanupContainer(t, container) }
			} else {
				t.Skipf("MySQL integration requires TENON_TEST_MYSQL_DSN, Docker/Testcontainers, or a started Apple container runtime (%s)", appleContainerStatus())
			}
		}
	case migrate.DialectPostgres:
		if envDSN := os.Getenv("TENON_TEST_POSTGRES_DSN"); envDSN != "" {
			if os.Getenv("TENON_TEST_RESET_DB") != "1" {
				t.Skip("external PostgreSQL DSN requires TENON_TEST_RESET_DB=1 and a disposable database")
			}
			resetOK = true
			dsn = envDSN
			var err error
			dialector, err = externalPostgresDialector(dsn)
			if err != nil {
				t.Fatal(err)
			}
			cleanup = func() {}
		} else {
			var container *tcpostgres.PostgresContainer
			var err error
			if dockerAvailable() {
				container, err = tcpostgres.Run(ctx, "postgres:17-alpine", tcpostgres.WithDatabase("tenon"), tcpostgres.WithUsername("tenon"), tcpostgres.WithPassword("tenon"), tcpostgres.BasicWaitStrategies())
			}
			if err == nil && container != nil {
				containerDSN, dsnErr := container.ConnectionString(ctx, "sslmode=disable")
				if dsnErr != nil {
					t.Fatal(dsnErr)
				}
				dsn = containerDSN
				dialector = postgres.Open(dsn)
				resetOK = true
				cleanup = func() { testcontainers.CleanupContainer(t, container) }
			} else {
				t.Skipf("PostgreSQL integration requires TENON_TEST_POSTGRES_DSN, Docker/Testcontainers, or a started Apple container runtime (%s)", appleContainerStatus())
			}
		}
	default:
		t.Fatalf("unsupported dialect %q", dialect)
	}
	database, err := gormdb.New(dialector, gormdb.Config{Name: "identity-integration", MaxOpenConns: 8, MaxIdleConns: 4}, gormdb.WithoutSlowQueryLog())
	if err != nil {
		t.Fatal(err)
	}
	if cleanup == nil {
		cleanup = func() {}
	}
	originalCleanup := cleanup
	cleanup = func() {
		_ = database.Stop(context.Background())
		originalCleanup()
	}
	if err := database.Start(ctx); err != nil {
		cleanup()
		t.Fatal(err)
	}
	return integrationDatabase{database: database, dialect: dialect, dsn: dsn, resetOK: resetOK, cleanup: cleanup}
}

func externalPostgresDialector(dsn string) (gorm.Dialector, error) {
	if _, err := pgx.ParseConfig(dsn); err != nil {
		return nil, errors.New("TENON_TEST_POSTGRES_DSN is invalid")
	}
	return postgres.Open(dsn), nil
}

func dockerAvailable() bool {
	if _, err := exec.LookPath("docker"); err != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, "docker", "info").Run() == nil
}

func appleContainerStatus() string {
	if _, err := exec.LookPath("container"); err != nil {
		return "container command not found"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	output, err := exec.CommandContext(ctx, "container", "image", "ls").CombinedOutput()
	if err != nil {
		message := strings.TrimSpace(string(output))
		if message == "" {
			message = err.Error()
		}
		return fmt.Sprintf("container image ls failed: %s", message)
	}
	return "container image ls succeeded; export an external DSN or provision a database before running this suite"
}
