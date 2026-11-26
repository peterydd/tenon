package main

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunRejectsInvalidCommandAndRedactsDSN(t *testing.T) {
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
	if err := run(context.Background(), []string{"credential-sentinel"}, env, &out); err == nil || strings.Contains(err.Error()+out.String(), dsn) {
		t.Fatalf("err=%v output=%q", err, out.String())
	}
}

func TestRunMigratesSQLiteExplicitly(t *testing.T) {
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
	var out bytes.Buffer
	if err := run(context.Background(), []string{"up"}, env, &out); err != nil {
		t.Fatal(err)
	}
}
