package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/peterydd/tenon/auth/token"
	gormdb "github.com/peterydd/tenon/database/gorm"
	"github.com/peterydd/tenon/database/migrate"
	"github.com/peterydd/tenon/examples/identity/internal/appconfig"
	tenonotel "github.com/peterydd/tenon/observability/otel"
)

func TestRunRejectsInvalidConfigurationSafely(t *testing.T) {
	dsn := "credential-sentinel"
	env := func(key string) string {
		if key == "TENON_DATABASE_DIALECT" {
			return "sqlite"
		}
		if key == "TENON_DATABASE_DSN" {
			return dsn
		}
		return ""
	}
	var out bytes.Buffer
	if err := run(context.Background(), env, &out); err == nil || strings.Contains(err.Error()+out.String(), dsn) {
		t.Fatalf("err=%v output=%q", err, out.String())
	}
}

func TestServerSchemaCheckDoesNotCreateTables(t *testing.T) {
	path := filepath.Join(t.TempDir(), "identity.db")
	database, err := gormdb.New(sqlite.Open(path), gormdb.Config{Name: "identity"})
	if err != nil {
		t.Fatal(err)
	}
	if err := database.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer database.Stop(context.Background())
	telemetry, err := tenonotel.New(context.Background(), tenonotel.Config{ServiceName: "test", Disabled: true}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	defer telemetry.Stop(context.Background())
	public, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &appconfig.Config{
		Database: appconfig.Database{MigrationDialect: migrate.DialectSQLite, MigrationDirectory: "sqlite"},
		Token:    tokenConfig("test", public, private), HTTPAddress: "127.0.0.1:0", FamilyTTL: 30 * 24 * time.Hour,
		ShutdownTimeout: time.Second, ReadHeaderTimeout: time.Second, ReadTimeout: time.Second, WriteTimeout: time.Second, IdleTimeout: time.Second,
	}
	application, _, err := newApplication(database, cfg, telemetry, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	if err := application.Run(context.Background()); err == nil || !strings.Contains(err.Error(), "database-schema") {
		t.Fatalf("startup err=%v", err)
	}
	inspect, err := gormdb.New(sqlite.Open(path), gormdb.Config{Name: "inspect"})
	if err != nil {
		t.Fatal(err)
	}
	defer inspect.Stop(context.Background())
	var count int
	if err := inspect.SQL().QueryRow("SELECT count(*) FROM sqlite_master WHERE type='table'").Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("schema check created %d tables", count)
	}
}

func tokenConfig(kid string, public ed25519.PublicKey, private ed25519.PrivateKey) token.Config {
	return token.Config{Issuer: "issuer", Audiences: []string{"audience"}, ActiveKeyID: kid, PrivateKey: private, PublicKeys: map[string]ed25519.PublicKey{kid: public}}
}
