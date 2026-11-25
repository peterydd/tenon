package migrations_test

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	gormdb "github.com/peterydd/tenon/database/gorm"
	"github.com/peterydd/tenon/database/migrate"
	"github.com/peterydd/tenon/examples/identity/migrations"
)

const (
	adminRoleID       = "019b14d8-0000-7000-8000-000000000001"
	usersReadID       = "019b14d8-0000-7000-8000-000000000002"
	usersWriteID      = "019b14d8-0000-7000-8000-000000000003"
	rolesReadID       = "019b14d8-0000-7000-8000-000000000004"
	permissionsReadID = "019b14d8-0000-7000-8000-000000000005"
)

func startSQLite(t *testing.T) *sql.DB {
	t.Helper()
	database, err := gormdb.New(sqlite.Open(filepath.Join(t.TempDir(), "identity.db")), gormdb.Config{Name: "identity"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Stop(context.Background()) })
	if err := database.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	db := database.SQL()
	if _, err := db.ExecContext(context.Background(), "PRAGMA foreign_keys = ON"); err != nil {
		t.Fatal(err)
	}
	return db
}

func applySQLite(t *testing.T) (*sql.DB, *migrate.Runner) {
	t.Helper()
	db := startSQLite(t)
	runner, err := migrate.NewRunner(db, migrate.DialectSQLite, migrations.FS, "sqlite")
	if err != nil {
		t.Fatal(err)
	}
	if err := runner.Up(context.Background()); err != nil {
		t.Fatal(err)
	}
	return db, runner
}

func TestSQLiteIdentityMigrationCreatesSchemaAndCatalog(t *testing.T) {
	db, _ := applySQLite(t)
	for _, table := range []string{"users", "roles", "permissions", "user_roles", "role_permissions", "token_families", "refresh_tokens"} {
		var count int
		if err := db.QueryRowContext(context.Background(), "SELECT count(*) FROM sqlite_master WHERE type='table' AND name=?", table).Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count != 1 {
			t.Fatalf("table %q count=%d", table, count)
		}
	}

	var roleCount int
	if err := db.QueryRowContext(context.Background(), "SELECT count(*) FROM roles WHERE id=? AND key=?", adminRoleID, "admin").Scan(&roleCount); err != nil {
		t.Fatal(err)
	}
	if roleCount != 1 {
		t.Fatalf("admin role count=%d", roleCount)
	}
	var permissionCount int
	if err := db.QueryRowContext(context.Background(), "SELECT count(*) FROM permissions").Scan(&permissionCount); err != nil {
		t.Fatal(err)
	}
	if permissionCount != 4 {
		t.Fatalf("permission count=%d", permissionCount)
	}
	var pairCount int
	if err := db.QueryRowContext(context.Background(), "SELECT count(*) FROM role_permissions WHERE role_id=?", adminRoleID).Scan(&pairCount); err != nil {
		t.Fatal(err)
	}
	if pairCount != 4 {
		t.Fatalf("admin permission count=%d", pairCount)
	}
	for _, id := range []string{usersReadID, usersWriteID, rolesReadID, permissionsReadID} {
		var count int
		if err := db.QueryRowContext(context.Background(), "SELECT count(*) FROM role_permissions WHERE role_id=? AND permission_id=?", adminRoleID, id).Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count != 1 {
			t.Fatalf("seed pair role=%s permission=%s count=%d", adminRoleID, id, count)
		}
	}
	var users int
	if err := db.QueryRowContext(context.Background(), "SELECT count(*) FROM users").Scan(&users); err != nil {
		t.Fatal(err)
	}
	if users != 0 {
		t.Fatalf("seeded users=%d", users)
	}
}

func TestSQLiteIdentityMigrationEnforcesConstraints(t *testing.T) {
	db, _ := applySQLite(t)
	ctx := context.Background()
	if _, err := db.ExecContext(ctx, "INSERT INTO users (id,email,password_hash,status,created_at,updated_at) VALUES (?,?,?,?,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)", "u1", "person@example.test", "hash", "active"); err != nil {
		t.Fatal(err)
	}
	checks := []struct {
		name string
		stmt string
		args []any
	}{
		{"duplicate email", "INSERT INTO users (id,email,password_hash,status,created_at,updated_at) VALUES (?,?,?,?,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)", []any{"u2", "person@example.test", "hash", "active"}},
		{"invalid status", "INSERT INTO users (id,email,password_hash,status,created_at,updated_at) VALUES (?,?,?,?,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)", []any{"u3", "other", "hash", "pending"}},
		{"duplicate role key", "INSERT INTO roles (id,key,name,description,created_at,updated_at) VALUES (?,?,?,?,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)", []any{"r1", "admin", "Admin", "duplicate"}},
		{"duplicate permission key", "INSERT INTO permissions (id,key,description,created_at,updated_at) VALUES (?,?,?,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)", []any{"p1", "users.read", "duplicate"}},
	}
	for _, check := range checks {
		t.Run(check.name, func(t *testing.T) {
			if _, err := db.ExecContext(ctx, check.stmt, check.args...); err == nil {
				t.Fatal("constraint accepted invalid row")
			}
		})
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO token_families (id,user_id,expires_at,created_at) VALUES (?,?,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)", "f1", "missing"); err == nil {
		t.Fatal("foreign key accepted missing user")
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO roles (id,key,name,description,created_at,updated_at) VALUES (?,?,?,?,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)", "r1", "reader", "Reader", "reader"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO permissions (id,key,description,created_at,updated_at) VALUES (?,?,?,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)", "p1", "custom.read", "custom"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO user_roles (user_id,role_id) VALUES (?,?)", "u1", "r1"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO role_permissions (role_id,permission_id) VALUES (?,?)", "r1", "p1"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO token_families (id,user_id,expires_at,created_at) VALUES (?,?,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)", "f1", "u1"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO refresh_tokens (id,family_id,parent_id,token_digest,expires_at,created_at) VALUES (?,?,?,?,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)", "t1", "f1", nil, []byte(strings.Repeat("a", 32))); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO refresh_tokens (id,family_id,parent_id,token_digest,expires_at,created_at) VALUES (?,?,?,?,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)", "t2", "f1", "t1", []byte(strings.Repeat("b", 32))); err != nil {
		t.Fatal(err)
	}
	for _, check := range []struct {
		name string
		stmt string
		args []any
	}{
		{"duplicate digest", "INSERT INTO refresh_tokens (id,family_id,token_digest,expires_at,created_at) VALUES (?,?,?,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)", []any{"t3", "f1", []byte(strings.Repeat("a", 32))}},
		{"duplicate parent", "INSERT INTO refresh_tokens (id,family_id,parent_id,token_digest,expires_at,created_at) VALUES (?,?,?,?,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)", []any{"t4", "f1", "t1", []byte(strings.Repeat("c", 32))}},
		{"missing family", "INSERT INTO refresh_tokens (id,family_id,token_digest,expires_at,created_at) VALUES (?,?,?,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)", []any{"t5", "missing", []byte(strings.Repeat("d", 32))}},
	} {
		t.Run(check.name, func(t *testing.T) {
			if _, err := db.ExecContext(ctx, check.stmt, check.args...); err == nil {
				t.Fatal("constraint accepted invalid row")
			}
		})
	}
}

func TestSQLiteIdentityMigrationDownRemovesSchema(t *testing.T) {
	db, runner := applySQLite(t)
	if err := runner.DownTo(context.Background(), 0); err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"users", "roles", "permissions", "user_roles", "role_permissions", "token_families", "refresh_tokens"} {
		var count int
		if err := db.QueryRowContext(context.Background(), "SELECT count(*) FROM sqlite_master WHERE type='table' AND name=?", table).Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count != 0 {
			t.Fatalf("table %q remains after down", table)
		}
	}
}
