package appconfig

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"gorm.io/gorm"
)

func TestLoadRejectsMissingAndMalformedSecretsWithoutEchoingThem(t *testing.T) {
	secret := "credential-sentinel"
	env := map[string]string{"TENON_DATABASE_DIALECT": "sqlite", "TENON_DATABASE_DSN": ":memory:", "TENON_AUTH_ISSUER": secret}
	if _, err := Load(func(key string) string { return env[key] }, ModeServer); err == nil || strings.Contains(err.Error(), secret) {
		t.Fatalf("err=%v", err)
	}
}

func TestLoadAcceptsStrictEd25519Configuration(t *testing.T) {
	public, private, _ := ed25519.GenerateKey(nil)
	keys, _ := json.Marshal(map[string]string{"active": base64.StdEncoding.EncodeToString(public)})
	env := map[string]string{
		"TENON_DATABASE_DIALECT": "sqlite", "TENON_DATABASE_DSN": ":memory:",
		"TENON_AUTH_ISSUER": "tenon", "TENON_AUTH_AUDIENCE": "identity", "TENON_AUTH_ACTIVE_KID": "active",
		"TENON_AUTH_PRIVATE_KEY_BASE64": base64.StdEncoding.EncodeToString(private), "TENON_AUTH_PUBLIC_KEYS_JSON": string(keys),
		"TENON_HTTP_ADDR": "127.0.0.1:0",
	}
	if _, err := Load(func(key string) string { return env[key] }, ModeServer); err != nil {
		t.Fatal(err)
	}
}

func TestSQLiteDatabaseEnablesForeignKeysOnApplicationConnections(t *testing.T) {
	database, err := LoadDatabase(func(key string) string {
		if key == "TENON_DATABASE_DIALECT" {
			return "sqlite"
		}
		if key == "TENON_DATABASE_DSN" {
			return ":memory:"
		}
		return ""
	})
	if err != nil {
		t.Fatal(err)
	}
	db, err := gorm.Open(database.Dialector, &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	connection, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	connection.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = connection.Close() })
	var enabled int
	if err := db.Raw("PRAGMA foreign_keys").Scan(&enabled).Error; err != nil {
		t.Fatal(err)
	}
	if enabled != 1 {
		t.Fatalf("PRAGMA foreign_keys = %d, want 1", enabled)
	}
}
