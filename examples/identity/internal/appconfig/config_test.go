package appconfig

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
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
