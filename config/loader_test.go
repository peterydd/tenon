package config_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/peterydd/tenon/config"
)

type rejectingSecret string

func (r *rejectingSecret) UnmarshalText(text []byte) error {
	return fmt.Errorf("invalid token value %s", text)
}

type testConfig struct {
	HTTP struct {
		Addr string `koanf:"addr" validate:"required"`
		Port int    `koanf:"port" validate:"min=1,max=65535"`
	} `koanf:"http"`
}

func TestLoadAppliesSourcesInDocumentedOrder(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("http:\n  addr: yaml\n  port: 8081\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TENON_HTTP__ADDR", "environment")
	t.Setenv("TENON_HTTP__PORT", "8082")

	var got testConfig
	err := config.Load(&got, config.Options{
		Defaults:  map[string]any{"http.addr": "default", "http.port": 8080},
		YAMLFile:  path,
		EnvPrefix: "TENON_",
		Overrides: map[string]any{"http.port": 9090},
	})
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if got.HTTP.Addr != "environment" || got.HTTP.Port != 9090 {
		t.Fatalf("config = %#v", got)
	}
}

func TestLoadMapsDoubleUnderscoreToNestedKey(t *testing.T) {
	t.Setenv("TENON_DATABASE__MAX_IDLE_CONNS", "7")
	type databaseConfig struct {
		Database struct {
			MaxIdleConns int `koanf:"max_idle_conns"`
		} `koanf:"database"`
	}
	var got databaseConfig
	if err := config.Load(&got, config.Options{EnvPrefix: "TENON_"}); err != nil {
		t.Fatal(err)
	}
	if got.Database.MaxIdleConns != 7 {
		t.Fatalf("MaxIdleConns = %d, want 7", got.Database.MaxIdleConns)
	}
}

func TestLoadReturnsValidationError(t *testing.T) {
	var got testConfig
	err := config.Load(&got, config.Options{Defaults: map[string]any{"http.port": 8080}})
	if err == nil || !strings.Contains(err.Error(), "HTTP.Addr") {
		t.Fatalf("Load() error = %v, want required field error", err)
	}
}

func TestLoadRejectsMissingExplicitYAMLFile(t *testing.T) {
	var got testConfig
	err := config.Load(&got, config.Options{YAMLFile: filepath.Join(t.TempDir(), "missing.yaml")})
	if err == nil || !strings.Contains(err.Error(), "load YAML") {
		t.Fatalf("Load() error = %v", err)
	}
}

func TestLoadRedactsSensitiveValuesFromDecodeErrors(t *testing.T) {
	type secretConfig struct {
		Token rejectingSecret `koanf:"token"`
	}
	var got secretConfig
	err := config.Load(&got, config.Options{
		Defaults: map[string]any{"token": "Bearer private"},
	})
	if err == nil {
		t.Fatal("Load() error = nil")
	}
	if strings.Contains(err.Error(), "Bearer private") {
		t.Fatalf("Load() leaked sensitive value: %v", err)
	}
	if !strings.Contains(err.Error(), "[REDACTED]") {
		t.Fatalf("Load() error = %v, want redaction marker", err)
	}
}
