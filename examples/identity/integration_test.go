//go:build integration

package identity_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync"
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
	cleanup  func()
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
	assertIdentityConstraints(t, ctx, db.GORM())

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

	repo, users, authService, tokenManager := newIdentityServices(t, db.GORM())
	admin, err := users.BootstrapAdmin(ctx, "Admin@Example.Test", "integration password")
	if err != nil {
		t.Fatal(err)
	}
	if admin.Email != "admin@example.test" || len(admin.Roles) != 1 || admin.Roles[0].Key != "admin" {
		t.Fatalf("bootstrap result = %+v", admin)
	}
	if _, err := users.BootstrapAdmin(ctx, "admin@example.test", "different password"); err == nil {
		t.Fatal("bootstrap reset or replaced an existing administrator")
	}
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

	// Two concurrent rotations of one token are coordinated by the repository;
	// exactly one can commit and the replay then revokes the entire Family.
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
			pair, rotateErr := authService.Refresh(ctx, first.RefreshToken)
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

	if err := runner.DownTo(ctx, 0); err != nil {
		t.Fatal(err)
	}
	if err := checker.Check(ctx); err == nil {
		t.Fatal("schema checker accepted rolled-back schema")
	}
	assertIdentityTablesAbsent(t, ctx, gormHandle, contract.dialect)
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
}

func newIdentityServices(t *testing.T, gormDB *gorm.DB) (*repository.Repository, *service.UserService, *service.AuthService, *token.Manager) {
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
	return repo, users, authService, tokens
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
	} {
		if err := db.WithContext(ctx).Create(row).Error; err == nil {
			t.Fatal("refresh token uniqueness constraint accepted duplicate")
		}
	}
}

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
	var cleanup func()
	switch dialect {
	case migrate.DialectMySQL:
		if dsn := os.Getenv("TENON_TEST_MYSQL_DSN"); dsn != "" {
			dialector = mysql.New(mysql.Config{DSN: dsn, SkipInitializeWithVersion: true})
			cleanup = func() {}
		} else {
			var container *tcmysql.MySQLContainer
			var err error
			if dockerAvailable() {
				container, err = tcmysql.Run(ctx, "mysql:8.4", tcmysql.WithDatabase("tenon"), tcmysql.WithUsername("tenon"), tcmysql.WithPassword("tenon"))
			}
			if err == nil && container != nil {
				dsn, dsnErr := container.ConnectionString(ctx, "parseTime=true")
				if dsnErr != nil {
					t.Fatal(dsnErr)
				}
				dialector = mysql.New(mysql.Config{DSN: dsn, SkipInitializeWithVersion: true})
				cleanup = func() { testcontainers.CleanupContainer(t, container) }
			} else {
				t.Skipf("MySQL integration requires TENON_TEST_MYSQL_DSN, Docker/Testcontainers, or a started Apple container runtime (%s)", appleContainerStatus())
			}
		}
	case migrate.DialectPostgres:
		if dsn := os.Getenv("TENON_TEST_POSTGRES_DSN"); dsn != "" {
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
				dsn, dsnErr := container.ConnectionString(ctx, "sslmode=disable")
				if dsnErr != nil {
					t.Fatal(dsnErr)
				}
				dialector = postgres.Open(dsn)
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
	return integrationDatabase{database: database, dialect: dialect, cleanup: cleanup}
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
	return exec.Command("docker", "info").Run() == nil
}

func appleContainerStatus() string {
	if _, err := exec.LookPath("container"); err != nil {
		return "container command not found"
	}
	output, err := exec.Command("container", "image", "ls").CombinedOutput()
	if err != nil {
		message := strings.TrimSpace(string(output))
		if message == "" {
			message = err.Error()
		}
		return fmt.Sprintf("container image ls failed: %s", message)
	}
	return "container image ls succeeded; export an external DSN or provision a database before running this suite"
}
