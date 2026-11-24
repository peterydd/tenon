package main

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/peterydd/tenon/database/migrate"
)

func TestRunRejectsInvalidInputWithoutCredentials(t *testing.T) {
	for _, tt := range []struct {
		name         string
		args         []string
		dialect, dsn string
	}{
		{"missing command", nil, "sqlite", "credential-sentinel"},
		{"extra argument", []string{"up", "extra"}, "sqlite", "credential-sentinel"},
		{"unsupported command", []string{"credential-sentinel"}, "sqlite", "credential-sentinel"},
		{"empty DSN", []string{"up"}, "mysql", ""},
		{"unsupported dialect", []string{"up"}, "credential-sentinel", "credential-sentinel"},
		{"invalid default MySQL DSN", []string{"up"}, "", "credential-sentinel"},
		{"invalid PostgreSQL DSN", []string{"up"}, "postgres", "credential-sentinel"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var output bytes.Buffer
			env := func(key string) string {
				if key == "TENON_DATABASE_DIALECT" {
					return tt.dialect
				}
				return tt.dsn
			}
			err := run(context.Background(), tt.args, env, &output)
			if err == nil {
				t.Fatal("invalid input was accepted")
			}
			if strings.Contains(err.Error()+output.String(), "credential-sentinel") {
				t.Fatal("credentials escaped into output")
			}
		})
	}
}

func TestRunAppliesInspectsAndRollsBackSQLite(t *testing.T) {
	dsn := filepath.Join(t.TempDir(), "widgets.db")
	env := func(key string) string {
		if key == "TENON_DATABASE_DIALECT" {
			return "sqlite"
		}
		return dsn
	}
	command := func(name string) string {
		t.Helper()
		var output bytes.Buffer
		if err := run(context.Background(), []string{name}, env, &output); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		return output.String()
	}
	command("up")
	if got := command("version"); got != "1\n" {
		t.Fatalf("version after up = %q", got)
	}
	var statuses []migrate.Status
	if err := json.Unmarshal([]byte(command("status")), &statuses); err != nil {
		t.Fatal(err)
	}
	if len(statuses) != 1 || statuses[0].Version != 1 || !statuses[0].Applied {
		t.Fatalf("status after up = %+v", statuses)
	}
	command("down")
	if got := command("version"); got != "0\n" {
		t.Fatalf("version after down = %q", got)
	}
	if err := json.Unmarshal([]byte(command("status")), &statuses); err != nil {
		t.Fatal(err)
	}
	if len(statuses) != 1 || statuses[0].Applied {
		t.Fatalf("status after down = %+v", statuses)
	}
}
