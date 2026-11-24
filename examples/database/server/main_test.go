package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/glebarez/sqlite"
	gormdb "github.com/peterydd/tenon/database/gorm"
	"github.com/peterydd/tenon/database/migrate"
	tenonotel "github.com/peterydd/tenon/observability/otel"
)

func TestRunRejectsInvalidDatabaseConfigurationSafely(t *testing.T) {
	for _, tt := range []struct{ name, dialect, dsn string }{
		{"empty DSN", "", ""},
		{"unknown dialect", "credential-sentinel", "credential-sentinel"},
		{"invalid default MySQL DSN", "", "credential-sentinel"},
		{"invalid PostgreSQL DSN", "postgres", "credential-sentinel"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var output bytes.Buffer
			env := func(key string) string {
				if key == "TENON_DATABASE_DIALECT" {
					return tt.dialect
				}
				if key == "TENON_DATABASE_DSN" {
					return tt.dsn
				}
				return ""
			}
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			err := run(ctx, env, &output)
			if err == nil {
				t.Fatal("invalid database configuration was accepted")
			}
			if strings.Contains(err.Error()+output.String(), "credential-sentinel") {
				t.Fatal("credentials escaped into output")
			}
		})
	}
}

func testDatabase(t *testing.T) *gormdb.Database {
	t.Helper()
	db, err := gormdb.New(sqlite.Open(filepath.Join(t.TempDir(), "widgets.db")), gormdb.Config{Name: "widgets"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Stop(context.Background()); err != nil {
			t.Error(err)
		}
	})
	if err := db.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	return db
}

func testTelemetry(t *testing.T) *tenonotel.Provider {
	t.Helper()
	telemetry, err := tenonotel.New(context.Background(), tenonotel.Config{ServiceName: "test", Disabled: true}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := telemetry.Stop(context.Background()); err != nil {
			t.Error(err)
		}
	})
	return telemetry
}

func TestApplicationRefusesPendingSchemaWithoutCreatingTables(t *testing.T) {
	db := testDatabase(t)
	application, _, err := newApplication(db, migrate.DialectSQLite, "sqlite", testTelemetry(t), slog.New(slog.NewTextHandler(io.Discard, nil)), "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := application.Run(ctx); err == nil || !strings.Contains(err.Error(), "database-schema") {
		t.Fatalf("startup should fail at schema checker: %v", err)
	}
	// App rollback closes its pool; reopen the file and inspect persisted state.
	reopened, err := gormdb.New(sqlite.Open(db.GORM().Dialector.(*sqlite.Dialector).DSN), gormdb.Config{Name: "inspect"})
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Stop(context.Background())
	var count int
	if err := reopened.SQL().QueryRow("SELECT count(*) FROM sqlite_master WHERE type='table'").Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("startup mutated database: %d tables", count)
	}
}

func TestWidgetResponsesHealthAndMetrics(t *testing.T) {
	db := testDatabase(t)
	// Handwritten fixture makes the handler contract independent of its GORM model.
	if _, err := db.SQL().Exec("CREATE TABLE widgets (id INTEGER PRIMARY KEY, name TEXT NOT NULL, created_at DATETIME NOT NULL); INSERT INTO widgets VALUES (7, 'sample', '2026-01-02 03:04:05')"); err != nil {
		t.Fatal(err)
	}
	_, router, err := newApplication(db, migrate.DialectSQLite, "sqlite", testTelemetry(t), slog.New(slog.NewTextHandler(io.Discard, nil)), "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	request := func(path string, want int) *httptest.ResponseRecorder {
		t.Helper()
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))
		if recorder.Code != want {
			t.Fatalf("%s: status=%d body=%s", path, recorder.Code, recorder.Body)
		}
		return recorder
	}
	response := request("/widgets/7", http.StatusOK)
	var widget map[string]any
	if err := json.Unmarshal(response.Body.Bytes(), &widget); err != nil {
		t.Fatal(err)
	}
	if len(widget) != 3 || widget["id"] != float64(7) || widget["name"] != "sample" || widget["created_at"] != "2026-01-02T03:04:05Z" {
		t.Fatalf("widget = %#v", widget)
	}
	missing := request("/widgets/1", http.StatusNotFound)
	if !strings.Contains(missing.Body.String(), `"type":"widget_not_found"`) || !strings.Contains(missing.Body.String(), "The requested widget does not exist") {
		t.Fatalf("missing response = %s", missing.Body)
	}
	request("/livez", http.StatusOK)
	request("/readyz", http.StatusServiceUnavailable)
	metrics := request("/metrics", http.StatusOK)
	if !strings.Contains(metrics.Body.String(), `tenon_database_connections_open{database="widgets",dialect="sqlite"}`) || !strings.Contains(metrics.Body.String(), "tenon_http_requests_total") {
		t.Fatal("database or HTTP metrics are missing")
	}
	// Mark the already-created hand-written fixture as applied using a real Runner.
	runner, err := migrate.NewRunner(db.SQL(), migrate.DialectSQLite, fstest.MapFS{"00001_fixture.sql": &fstest.MapFile{Data: []byte("-- +goose Up\nSELECT 1;\n-- +goose Down\nSELECT 1;\n")}}, ".")
	if err != nil {
		t.Fatal(err)
	}
	if err := runner.Up(context.Background()); err != nil {
		t.Fatal(err)
	}
	request("/readyz", http.StatusOK)
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/widgets/7", nil).WithContext(canceled))
	if recorder.Code != http.StatusInternalServerError {
		t.Fatalf("query ignored canceled request: %d", recorder.Code)
	}
	if _, err := db.SQL().Exec("DROP TABLE widgets"); err != nil {
		t.Fatal(err)
	}
	failed := request("/widgets/7", http.StatusInternalServerError)
	if !strings.Contains(failed.Body.String(), `"type":"internal_error"`) || strings.Contains(failed.Body.String(), "no such table") {
		t.Fatalf("unsafe failure response = %s", failed.Body)
	}
}
