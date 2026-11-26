package main

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunRequiresExplicitBootstrapInputs(t *testing.T) {
	dsn := filepath.Join(t.TempDir(), "identity.db")
	env := func(key string) string {
		if key == "TENON_DATABASE_DIALECT" {
			return "sqlite"
		}
		if key == "TENON_DATABASE_DSN" {
			return dsn
		}
		return ""
	}
	if err := run(context.Background(), []string{"extra"}, env); err == nil {
		t.Fatal("extra argument accepted")
	}
	if err := run(context.Background(), nil, env); err == nil || strings.Contains(err.Error(), dsn) {
		t.Fatalf("err=%v", err)
	}
}
