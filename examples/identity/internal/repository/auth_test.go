package repository_test

import (
	"context"
	"crypto/sha256"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	gormdb "github.com/peterydd/tenon/database/gorm"
	"github.com/peterydd/tenon/database/migrate"
	"github.com/peterydd/tenon/examples/identity/internal/model"
	"github.com/peterydd/tenon/examples/identity/internal/repository"
	"github.com/peterydd/tenon/examples/identity/internal/service"
	"github.com/peterydd/tenon/examples/identity/migrations"
	"gorm.io/gorm"
)

const userID = "019b14d8-0000-7000-8000-000000000010"

func testDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gormdb.New(sqlite.Open(filepath.Join(t.TempDir(), "identity.db")), gormdb.Config{Name: "identity"})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL().ExecContext(context.Background(), "PRAGMA foreign_keys = ON"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Stop(context.Background()) })
	runner, err := migrate.NewRunner(db.SQL(), migrate.DialectSQLite, migrations.FS, "sqlite")
	if err != nil {
		t.Fatal(err)
	}
	if err := runner.Up(context.Background()); err != nil {
		t.Fatal(err)
	}
	return db.GORM()
}

func seedUser(t *testing.T, db *gorm.DB, status string) {
	t.Helper()
	err := db.Create(&model.User{ID: userID, Email: "person@example.test", PasswordHash: "old-hash", Status: status, CreatedAt: time.Now(), UpdatedAt: time.Now()}).Error
	if err != nil {
		t.Fatal(err)
	}
}

func digest(seed string) [32]byte { return sha256.Sum256([]byte(seed)) }

func inputs(now time.Time) (service.FamilyInput, service.RefreshInput) {
	return service.FamilyInput{ID: "019b14d8-0000-7000-8000-000000000020", ExpiresAt: now.Add(time.Hour), CreatedAt: now}, service.RefreshInput{ID: "019b14d8-0000-7000-8000-000000000021", Digest: digest("first"), CreatedAt: now}
}

func TestLoginLookupAndSessionCreation(t *testing.T) {
	db := testDB(t)
	seedUser(t, db, "active")
	repo, err := repository.New(db)
	if err != nil {
		t.Fatal(err)
	}
	got, err := repo.FindLoginUser(context.Background(), " PERSON@example.TEST ")
	if err != nil || got.ID != userID || got.PasswordHash != "old-hash" || got.Status != "active" {
		t.Fatalf("user=%+v err=%v", got, err)
	}
	now := time.Date(2026, 11, 25, 1, 2, 3, 0, time.UTC)
	family, token := inputs(now)
	if err := repo.CreateLoginSession(context.Background(), "person@example.test", "old-hash", ptr("new-hash"), family, token); err != nil {
		t.Fatal(err)
	}
	var persisted model.User
	if err := db.First(&persisted, "id = ?", userID).Error; err != nil {
		t.Fatal(err)
	}
	if persisted.PasswordHash != "new-hash" {
		t.Fatalf("password hash=%q", persisted.PasswordHash)
	}
	var savedFamily model.TokenFamily
	if err := db.First(&savedFamily, "id = ?", family.ID).Error; err != nil {
		t.Fatal(err)
	}
	if savedFamily.UserID != userID || !savedFamily.ExpiresAt.Equal(family.ExpiresAt) {
		t.Fatalf("family=%+v", savedFamily)
	}
	var savedToken model.RefreshToken
	if err := db.First(&savedToken, "id = ?", token.ID).Error; err != nil {
		t.Fatal(err)
	}
	if savedToken.FamilyID != family.ID || savedToken.ExpiresAt != savedFamily.ExpiresAt {
		t.Fatalf("token=%+v", savedToken)
	}
}

func TestRotateRefreshReplayAndCallbackRollback(t *testing.T) {
	db := testDB(t)
	seedUser(t, db, "active")
	repo, err := repository.New(db)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 25, 1, 2, 3, 0, time.UTC)
	family, token := inputs(now)
	if err := repo.CreateLoginSession(context.Background(), "person@example.test", "old-hash", nil, family, token); err != nil {
		t.Fatal(err)
	}
	child := service.RefreshInput{ID: "019b14d8-0000-7000-8000-000000000022", Digest: digest("child"), CreatedAt: now.Add(time.Minute)}
	result, err := repo.RotateRefresh(context.Background(), token.Digest, child, now.Add(time.Minute), func(gotUser, gotFamily string) error {
		if gotUser != userID || gotFamily != family.ID {
			t.Fatalf("callback IDs %s/%s", gotUser, gotFamily)
		}
		return nil
	})
	if err != nil || result.Outcome != service.RotationRotated {
		t.Fatalf("result=%+v err=%v", result, err)
	}
	var used model.RefreshToken
	if err := db.First(&used, "id = ?", token.ID).Error; err != nil {
		t.Fatal(err)
	}
	if used.UsedAt == nil {
		t.Fatal("old token was not marked used")
	}
	result, err = repo.RotateRefresh(context.Background(), token.Digest, service.RefreshInput{ID: "019b14d8-0000-7000-8000-000000000023", Digest: digest("replay"), CreatedAt: now.Add(2 * time.Minute)}, now.Add(2*time.Minute), nil)
	if err != nil || result.Outcome != service.RotationReplay {
		t.Fatalf("replay result=%+v err=%v", result, err)
	}
	var revoked model.TokenFamily
	if err := db.First(&revoked, "id = ?", family.ID).Error; err != nil {
		t.Fatal(err)
	}
	if revoked.RevokedAt == nil {
		t.Fatal("replay did not revoke family")
	}
	if _, err := repo.RotateRefresh(context.Background(), child.Digest, service.RefreshInput{ID: "019b14d8-0000-7000-8000-000000000024", Digest: digest("child2"), CreatedAt: now.Add(3 * time.Minute)}, now.Add(3*time.Minute), nil); err != nil {
		t.Fatal(err)
	}
}

func TestRotateCallbackFailureRollsBack(t *testing.T) {
	db := testDB(t)
	seedUser(t, db, "active")
	repo, err := repository.New(db)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	family, token := inputs(now)
	if err := repo.CreateLoginSession(context.Background(), "person@example.test", "old-hash", nil, family, token); err != nil {
		t.Fatal(err)
	}
	callbackErr := errors.New("callback failed")
	child := service.RefreshInput{ID: "019b14d8-0000-7000-8000-000000000022", Digest: digest("child"), CreatedAt: now}
	if _, err := repo.RotateRefresh(context.Background(), token.Digest, child, now, func(string, string) error { return callbackErr }); !errors.Is(err, callbackErr) {
		t.Fatalf("err=%v", err)
	}
	var saved model.RefreshToken
	if err := db.First(&saved, "id = ?", token.ID).Error; err != nil {
		t.Fatal(err)
	}
	if saved.UsedAt != nil {
		t.Fatal("failed callback consumed token")
	}
	var count int64
	db.Model(&model.RefreshToken{}).Where("parent_id = ?", token.ID).Count(&count)
	if count != 0 {
		t.Fatalf("children=%d", count)
	}
}

func TestRotateConcurrentSameTokenOneWinner(t *testing.T) {
	db := testDB(t)
	seedUser(t, db, "active")
	repo, err := repository.New(db)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	family, token := inputs(now)
	if err := repo.CreateLoginSession(context.Background(), "person@example.test", "old-hash", nil, family, token); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	results := make(chan service.RotationResult, 2)
	errs := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			child := service.RefreshInput{ID: "019b14d8-0000-7000-8000-00000000002" + string(rune('2'+i)), Digest: digest(string(rune('a' + i))), CreatedAt: now}
			result, err := repo.RotateRefresh(context.Background(), token.Digest, child, now, nil)
			results <- result
			errs <- err
		}(i)
	}
	wg.Wait()
	close(results)
	close(errs)
	var rotated, replay int
	for result := range results {
		if result.Outcome == service.RotationRotated {
			rotated++
		}
		if result.Outcome == service.RotationReplay {
			replay++
		}
	}
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	if rotated != 1 || replay != 1 {
		t.Fatalf("rotated=%d replay=%d", rotated, replay)
	}
}

func TestResolveLogoutCleanupAndFreshPermissions(t *testing.T) {
	db := testDB(t)
	seedUser(t, db, "active")
	now := time.Now().UTC()
	role := "019b14d8-0000-7000-8000-000000000030"
	if err := db.Create(&model.Role{ID: role, Key: "reader", Name: "Reader", Description: "reader", CreatedAt: now, UpdatedAt: now}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.Permission{ID: "019b14d8-0000-7000-8000-000000000031", Key: "users.delete", Description: "delete", CreatedAt: now, UpdatedAt: now}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.RolePermission{RoleID: role, PermissionID: "019b14d8-0000-7000-8000-000000000031"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.UserRole{UserID: userID, RoleID: role}).Error; err != nil {
		t.Fatal(err)
	}
	repo, err := repository.New(db)
	if err != nil {
		t.Fatal(err)
	}
	family, token := inputs(now)
	if err := repo.CreateLoginSession(context.Background(), "person@example.test", "old-hash", nil, family, token); err != nil {
		t.Fatal(err)
	}
	identity, err := repo.Resolve(context.Background(), userID, family.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !identity.HasPermission("users.delete") {
		t.Fatal(identity.Permissions())
	}
	if err := repo.RevokeByDigest(context.Background(), token.Digest, now, "logout"); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Resolve(context.Background(), userID, family.ID); err == nil {
		t.Fatal("revoked family resolved")
	}
	if err := repo.RevokeByDigest(context.Background(), token.Digest, now, "logout"); err != nil {
		t.Fatal(err)
	}
	if err := repo.RevokeAll(context.Background(), userID, now, "logout_all"); err != nil {
		t.Fatal(err)
	}
	oldFamily, oldToken := inputs(now.Add(-2 * time.Hour))
	oldFamily.ID = "019b14d8-0000-0000-8000-000000000040"
	oldToken.ID = "019b14d8-0000-0000-8000-000000000041"
	oldToken.Digest = digest("old")
	oldFamily.ExpiresAt = now.Add(-time.Hour)
	if err := db.Create(&model.TokenFamily{ID: oldFamily.ID, UserID: userID, ExpiresAt: oldFamily.ExpiresAt, CreatedAt: oldFamily.CreatedAt}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.RefreshToken{ID: oldToken.ID, FamilyID: oldFamily.ID, TokenDigest: oldToken.Digest[:], ExpiresAt: oldFamily.ExpiresAt, CreatedAt: oldToken.CreatedAt}).Error; err != nil {
		t.Fatal(err)
	}
	deleted, err := repo.PurgeExpired(context.Background(), now.Add(-30*time.Minute))
	if err != nil || deleted != 1 {
		t.Fatalf("deleted=%d err=%v", deleted, err)
	}
	var remaining int64
	if err := db.Model(&model.RefreshToken{}).Where("id = ?", oldToken.ID).Count(&remaining).Error; err != nil {
		t.Fatal(err)
	}
	if remaining != 0 {
		t.Fatalf("expired child token remains: %d", remaining)
	}
}

func ptr(value string) *string { return &value }

var _ service.AuthRepository = (*repository.Repository)(nil)
