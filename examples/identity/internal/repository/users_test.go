package repository_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/peterydd/tenon/examples/identity/internal/model"
	"github.com/peterydd/tenon/examples/identity/internal/repository"
	"github.com/peterydd/tenon/examples/identity/internal/service"
	"gorm.io/gorm"
)

const (
	secondUserID = "019b14d8-0000-7000-8000-000000000011"
	familyOneID  = "019b14d8-0000-7000-8000-000000000030"
	familyTwoID  = "019b14d8-0000-7000-8000-000000000031"
)

func TestUserRepositoryCreateConflictAndStablePagination(t *testing.T) {
	db := testDB(t)
	repo, err := repository.New(db)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 25, 1, 2, 3, 0, time.UTC)
	for _, user := range []model.User{
		{ID: userID, Email: "first@example.test", PasswordHash: "hash-1", Status: "active", CreatedAt: now, UpdatedAt: now},
		{ID: secondUserID, Email: "second@example.test", PasswordHash: "hash-2", Status: "disabled", CreatedAt: now, UpdatedAt: now},
	} {
		if err := db.Create(&user).Error; err != nil {
			t.Fatal(err)
		}
	}
	if _, err := repo.CreateUser(context.Background(), service.UserCreateRecord{ID: "019b14d8-0000-7000-8000-000000000012", Email: "first@example.test", PasswordHash: "hash", Status: "active", CreatedAt: now, UpdatedAt: now}); err == nil {
		t.Fatal("duplicate email unexpectedly succeeded")
	}
	got, err := repo.ListUsers(context.Background(), service.Page{Limit: 50})
	if err != nil || len(got) != 2 || got[0].ID != userID || got[1].ID != secondUserID {
		t.Fatalf("users=%+v err=%v", got, err)
	}
	if _, err := repo.GetUser(context.Background(), "019b14d8-0000-7000-8000-000000000099"); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("missing user error=%v", err)
	}
}

func TestUserRepositoryDisableRevokesAllFamiliesAtomically(t *testing.T) {
	db := testDB(t)
	repo, err := repository.New(db)
	if err != nil {
		t.Fatal(err)
	}
	seedUser(t, db, "active")
	now := time.Date(2026, 11, 25, 2, 2, 3, 0, time.UTC)
	for _, family := range []model.TokenFamily{{ID: familyOneID, UserID: userID, ExpiresAt: now.Add(time.Hour), CreatedAt: now}, {ID: familyTwoID, UserID: userID, ExpiresAt: now.Add(time.Hour), CreatedAt: now}} {
		if err := db.Create(&family).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := repo.DisableUser(context.Background(), userID, now); err != nil {
		t.Fatal(err)
	}
	var user model.User
	if err := db.First(&user, "id = ?", userID).Error; err != nil {
		t.Fatal(err)
	}
	if user.Status != "disabled" {
		t.Fatalf("status=%s", user.Status)
	}
	var active int64
	db.Model(&model.TokenFamily{}).Where("user_id = ? AND revoked_at IS NULL", userID).Count(&active)
	if active != 0 {
		t.Fatalf("unrevoked families=%d", active)
	}
	var stillThere int64
	db.Model(&model.User{}).Where("id = ?", userID).Count(&stillThere)
	if stillThere != 1 {
		t.Fatalf("user physically deleted")
	}
}

func TestUserRepositoryReplaceRolesValidatesBeforeMutation(t *testing.T) {
	db := testDB(t)
	repo, err := repository.New(db)
	if err != nil {
		t.Fatal(err)
	}
	seedUser(t, db, "active")
	admin := "019b14d8-0000-7000-8000-000000000001"
	if err := db.Create(&model.UserRole{UserID: userID, RoleID: admin}).Error; err != nil {
		t.Fatal(err)
	}
	if err := repo.ReplaceRoles(context.Background(), userID, []string{admin, admin}, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	var count int64
	db.Model(&model.UserRole{}).Where("user_id = ?", userID).Count(&count)
	if count != 1 {
		t.Fatalf("deduplicated role count=%d", count)
	}
	if err := repo.ReplaceRoles(context.Background(), userID, []string{admin, "019b14d8-0000-7000-8000-000000000099"}, time.Now().UTC()); err == nil {
		t.Fatal("invalid role unexpectedly succeeded")
	}
	db.Model(&model.UserRole{}).Where("user_id = ?", userID).Count(&count)
	if count != 1 {
		t.Fatalf("invalid replacement mutated existing roles, count=%d", count)
	}
}

func TestUserRepositoryBootstrapAdminAssignsFixedRoleAndConflicts(t *testing.T) {
	db := testDB(t)
	repo, err := repository.New(db)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	record := service.UserCreateRecord{ID: "019b14d8-0000-7000-8000-000000000013", Email: "Admin@Example.Test", PasswordHash: "hash", Status: "active", CreatedAt: now, UpdatedAt: now}
	got, err := repo.BootstrapAdmin(context.Background(), record, "019b14d8-0000-7000-8000-000000000001")
	if err != nil || got.ID != record.ID {
		t.Fatalf("user=%+v err=%v", got, err)
	}
	var role model.UserRole
	if err := db.Where("user_id = ?", record.ID).First(&role).Error; err != nil {
		t.Fatal(err)
	}
	if role.RoleID != "019b14d8-0000-7000-8000-000000000001" {
		t.Fatalf("role=%+v", role)
	}
	if _, err := repo.BootstrapAdmin(context.Background(), record, role.RoleID); err == nil {
		t.Fatal("duplicate bootstrap unexpectedly succeeded")
	}
}
