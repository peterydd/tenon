package migrate_test

import (
	"context"
	"database/sql"
	"errors"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/glebarez/sqlite"
	gormdb "github.com/peterydd/tenon/database/gorm"
	"github.com/peterydd/tenon/database/migrate"
)

func startSQLiteSQL(t *testing.T) *sql.DB {
	t.Helper()
	database, err := gormdb.New(sqlite.Open(filepath.Join(t.TempDir(), "migrations.db")), gormdb.Config{Name: "migrations"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Stop(context.Background()) })
	if err := database.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	return database.SQL()
}

const widgetsSQL = `-- +goose Up
CREATE TABLE widgets (id INTEGER PRIMARY KEY, name TEXT NOT NULL);
-- +goose Down
DROP TABLE widgets;
`

const gadgetsSQL = `-- +goose Up
CREATE TABLE gadgets (id INTEGER PRIMARY KEY);
-- +goose Down
DROP TABLE gadgets;
`

func migrationFS() fstest.MapFS {
	return fstest.MapFS{"sqlite/00001_widgets.sql": {Data: []byte(widgetsSQL)}}
}

func newRunner(t *testing.T, db *sql.DB, migrations fs.FS) *migrate.Runner {
	t.Helper()
	runner, err := migrate.NewRunner(db, migrate.DialectSQLite, migrations, "sqlite")
	if err != nil {
		t.Fatal(err)
	}
	return runner
}

func tableCount(t *testing.T, db *sql.DB, name string) int {
	t.Helper()
	var count int
	if err := db.QueryRowContext(context.Background(), "SELECT count(*) FROM sqlite_master WHERE type='table' AND name=?", name).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

// Omitting delegation, using the wrong direction, or losing status values breaks this lifecycle.
func TestRunnerUpStatusVersionAndDown(t *testing.T) {
	db := startSQLiteSQL(t)
	runner := newRunner(t, db, migrationFS())
	ctx := context.Background()
	statuses, err := runner.Status(ctx)
	if err != nil || len(statuses) != 1 {
		t.Fatalf("initial Status() = %#v, %v", statuses, err)
	}
	if got := statuses[0]; got.Version != 1 || got.Source != "00001_widgets.sql" || got.Applied || !got.AppliedAt.IsZero() {
		t.Fatalf("initial status = %#v", got)
	}
	if err := runner.Up(ctx); err != nil {
		t.Fatal(err)
	}
	if got := tableCount(t, db, "widgets"); got != 1 {
		t.Fatalf("widgets table count after Up = %d", got)
	}
	if version, err := runner.Version(ctx); err != nil || version != 1 {
		t.Fatalf("Version() = %d, %v", version, err)
	}
	if _, err := db.ExecContext(ctx, "UPDATE goose_db_version SET tstamp = '2026-01-02 03:04:05' WHERE version_id = 1"); err != nil {
		t.Fatal(err)
	}
	statuses, err = runner.Status(ctx)
	if err != nil || len(statuses) != 1 {
		t.Fatalf("applied Status() = %#v, %v", statuses, err)
	}
	if got := statuses[0]; got.Version != 1 || got.Source != "00001_widgets.sql" || !got.Applied || !got.AppliedAt.Equal(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)) {
		t.Fatalf("applied status = %#v", got)
	}
	statuses[0] = migrate.Status{}
	statuses, err = runner.Status(ctx)
	if err != nil || len(statuses) != 1 || statuses[0].Version != 1 || !statuses[0].Applied {
		t.Fatalf("Status() after mutating returned values = %#v, %v", statuses, err)
	}
	if err := runner.DownOne(ctx); err != nil {
		t.Fatal(err)
	}
	if got := tableCount(t, db, "widgets"); got != 0 {
		t.Fatalf("widgets table count after DownOne = %d", got)
	}
	if version, err := runner.Version(ctx); err != nil || version != 0 {
		t.Fatalf("Version() after DownOne = %d, %v", version, err)
	}
	statuses, err = runner.Status(ctx)
	if err != nil || len(statuses) != 1 || statuses[0].Applied {
		t.Fatalf("Status() after DownOne = %#v, %v", statuses, err)
	}
}

// Treating DownTo as DownOne or rejecting zero would leave one of the tables behind.
func TestRunnerDownToRollsBackThroughTarget(t *testing.T) {
	db := startSQLiteSQL(t)
	migrations := migrationFS()
	migrations["sqlite/00002_gadgets.sql"] = &fstest.MapFile{Data: []byte(gadgetsSQL)}
	runner := newRunner(t, db, migrations)
	ctx := context.Background()
	if err := runner.Up(ctx); err != nil {
		t.Fatal(err)
	}
	if err := runner.DownTo(ctx, 1); err != nil {
		t.Fatal(err)
	}
	if version, err := runner.Version(ctx); err != nil || version != 1 {
		t.Fatalf("Version() after DownTo(1) = %d, %v", version, err)
	}
	if tableCount(t, db, "widgets") != 1 || tableCount(t, db, "gadgets") != 0 {
		t.Fatal("DownTo(1) did not preserve only the first migration")
	}
	if err := runner.Up(ctx); err != nil {
		t.Fatal(err)
	}
	if err := runner.DownTo(ctx, 0); err != nil {
		t.Fatal(err)
	}
	if version, err := runner.Version(ctx); err != nil || version != 0 {
		t.Fatalf("Version() after DownTo(0) = %d, %v", version, err)
	}
	if tableCount(t, db, "widgets") != 0 || tableCount(t, db, "gadgets") != 0 {
		t.Fatal("DownTo(0) did not roll back all migrations")
	}
}

// Losing any constructor guard would accept the corresponding unusable input.
func TestRunnerRejectsInvalidInputs(t *testing.T) {
	db := startSQLiteSQL(t)
	for _, tt := range []struct {
		name      string
		db        *sql.DB
		dialect   migrate.Dialect
		files     fs.FS
		directory string
	}{
		{"nil DB", nil, migrate.DialectSQLite, migrationFS(), "sqlite"},
		{"nil FS", db, migrate.DialectSQLite, nil, "sqlite"},
		{"empty directory", db, migrate.DialectSQLite, migrationFS(), ""},
		{"parent directory", db, migrate.DialectSQLite, migrationFS(), ".."},
		{"escaping directory", db, migrate.DialectSQLite, migrationFS(), "../sqlite"},
		{"unclean directory", db, migrate.DialectSQLite, migrationFS(), "sqlite/../sqlite"},
		{"absolute directory", db, migrate.DialectSQLite, migrationFS(), "/sqlite"},
		{"missing directory", db, migrate.DialectSQLite, migrationFS(), "missing"},
		{"file as directory", db, migrate.DialectSQLite, migrationFS(), "sqlite/00001_widgets.sql"},
		{"unsupported dialect", db, migrate.Dialect("sqlite"), migrationFS(), "sqlite"},
		{"empty dialect", db, "", migrationFS(), "sqlite"},
		{"no SQL files", db, migrate.DialectSQLite, fstest.MapFS{"sqlite/README.md": {Data: []byte("documentation")}}, "sqlite"},
		{"empty directory entries", db, migrate.DialectSQLite, fstest.MapFS{"sqlite": {Mode: fs.ModeDir}}, "sqlite"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if runner, err := migrate.NewRunner(tt.db, tt.dialect, tt.files, tt.directory); err == nil || runner != nil {
				t.Fatalf("NewRunner() = %v, %v, want rejection", runner, err)
			}
		})
	}
}

// Skipping either supported dialect mapping would reject a usable deployment configuration.
func TestRunnerAcceptsSupportedDialects(t *testing.T) {
	db := startSQLiteSQL(t)
	for _, dialect := range []migrate.Dialect{migrate.DialectMySQL, migrate.DialectPostgres, migrate.DialectSQLite} {
		t.Run(string(dialect), func(t *testing.T) {
			if _, err := migrate.NewRunner(db, dialect, migrationFS(), "sqlite"); err != nil {
				t.Fatal(err)
			}
		})
	}
	if got := tableCount(t, db, "goose_db_version"); got != 0 {
		t.Fatalf("NewRunner initialized metadata: table count = %d", got)
	}
}

// Lazy Goose parsing must not let irreversible or ambiguously annotated files pass construction.
func TestRunnerRejectsInvalidMigrationMarkers(t *testing.T) {
	db := startSQLiteSQL(t)
	for _, tt := range []struct{ name, sql string }{
		{"missing both", "SELECT 'private_sql_marker';\n"},
		{"missing Up", "-- +goose Down\nSELECT 'private_sql_marker';\n"},
		{"missing Down", "-- +goose Up\nSELECT 'private_sql_marker';\n"},
		{"duplicate Up", "-- +goose Up\n-- +goose Up\n-- +goose Down\n"},
		{"duplicate Down", "-- +goose Up\n-- +goose Down\n-- +goose Down\n"},
		{"reversed", "-- +goose Down\nSELECT 'private_sql_marker';\n-- +goose Up\n"},
		{"nonexact Up", "-- +goose Up extra\n-- +goose Down\n"},
		{"nonexact Down", "-- +goose Up\n-- +goose Down extra\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			migrations := fstest.MapFS{"sqlite/00001_widgets.sql": {Data: []byte(tt.sql)}}
			_, err := migrate.NewRunner(db, migrate.DialectSQLite, migrations, "sqlite")
			if err == nil || !strings.Contains(err.Error(), "00001_widgets.sql") {
				t.Fatalf("NewRunner() error = %v, want migration validation error", err)
			}
			if strings.Contains(err.Error(), "private_sql_marker") {
				t.Fatalf("NewRunner exposed migration SQL: %v", err)
			}
		})
	}
}

// Validating only the root or treating documentation as SQL misses the filesystem contract.
func TestRunnerValidatesNestedSQLAndIgnoresOtherFiles(t *testing.T) {
	db := startSQLiteSQL(t)
	migrations := migrationFS()
	migrations["sqlite/README.md"] = &fstest.MapFile{Data: []byte("no SQL annotations")}
	migrations["sqlite/helper.txt"] = &fstest.MapFile{Data: []byte("-- +goose Down")}
	migrations["sqlite/00009_unregistered.go"] = &fstest.MapFile{Data: []byte("package ignored")}
	migrations["sqlite/00001_widgets.sql"].Data = []byte(" \t-- +goose Up \t\r\nSELECT 1;\r\n\t-- +goose Down\t\r\nSELECT 1;\r\n")
	if _, err := migrate.NewRunner(db, migrate.DialectSQLite, migrations, "sqlite"); err != nil {
		t.Fatalf("valid trimmed markers rejected: %v", err)
	}
	migrations["sqlite/nested/00002_invalid.sql"] = &fstest.MapFile{Data: []byte("-- +goose Up\nSELECT 1;\n")}
	if _, err := migrate.NewRunner(db, migrate.DialectSQLite, migrations, "sqlite"); err == nil {
		t.Fatal("NewRunner accepted nested SQL without Down")
	}
}

type failingFS struct {
	fs.FS
	path    string
	openErr error
	readErr error
}

func (f failingFS) Open(name string) (fs.File, error) {
	if name == f.path && f.openErr != nil {
		return nil, f.openErr
	}
	file, err := f.FS.Open(name)
	if err != nil || name != f.path || f.readErr == nil {
		return file, err
	}
	return failingFile{File: file, err: f.readErr}, nil
}

type failingFile struct {
	fs.File
	err error
}

func (f failingFile) Read([]byte) (int, error) { return 0, f.err }

// Dropping walk, open, or scanner failures would make an incomplete migration set usable.
func TestRunnerPreservesFilesystemErrors(t *testing.T) {
	db := startSQLiteSQL(t)
	wantErr := errors.New("migration filesystem unavailable")
	for _, tt := range []struct {
		name string
		fs   fs.FS
	}{
		{"walk", failingFS{FS: migrationFS(), path: "sqlite", openErr: wantErr}},
		{"open", failingFS{FS: migrationFS(), path: "sqlite/00001_widgets.sql", openErr: wantErr}},
		{"scan", failingFS{FS: migrationFS(), path: "sqlite/00001_widgets.sql", readErr: wantErr}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := migrate.NewRunner(db, migrate.DialectSQLite, tt.fs, "sqlite"); !errors.Is(err, wantErr) {
				t.Fatalf("NewRunner() error = %v, want wrapped filesystem error", err)
			}
		})
	}
}

// Calling Goose with nil contexts panics, and losing caller cancellation could run unwanted DDL.
func TestRunnerRejectsNilContextsAndPreservesCancellation(t *testing.T) {
	runner := newRunner(t, startSQLiteSQL(t), migrationFS())
	for name, operation := range map[string]func(context.Context) error{
		"Up":      runner.Up,
		"DownOne": runner.DownOne,
		"DownTo":  func(ctx context.Context) error { return runner.DownTo(ctx, 0) },
		"Status":  func(ctx context.Context) error { _, err := runner.Status(ctx); return err },
		"Version": func(ctx context.Context) error { _, err := runner.Version(ctx); return err },
	} {
		t.Run(name, func(t *testing.T) {
			if err := operation(nil); err == nil {
				t.Fatal("operation accepted a nil context")
			}
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			if err := operation(ctx); !errors.Is(err, context.Canceled) {
				t.Fatalf("canceled operation error = %v", err)
			}
		})
	}
}

// Passing a negative target to Goose would allow an unsupported rollback boundary.
func TestRunnerRejectsNegativeDownToVersion(t *testing.T) {
	db := startSQLiteSQL(t)
	runner := newRunner(t, db, migrationFS())
	if err := runner.DownTo(context.Background(), -1); err == nil {
		t.Fatal("DownTo accepted a negative version")
	}
	if got := tableCount(t, db, "goose_db_version"); got != 0 {
		t.Fatalf("invalid DownTo initialized metadata: table count = %d", got)
	}
}

// Returning nil for Provider failures would falsely report success after pool shutdown.
func TestRunnerReportsOperationErrors(t *testing.T) {
	db := startSQLiteSQL(t)
	runner := newRunner(t, db, migrationFS())
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	for name, operation := range map[string]func(context.Context) error{
		"up":       runner.Up,
		"down one": runner.DownOne,
		"down to":  func(ctx context.Context) error { return runner.DownTo(ctx, 0) },
		"status":   func(ctx context.Context) error { _, err := runner.Status(ctx); return err },
		"version":  func(ctx context.Context) error { _, err := runner.Version(ctx); return err },
	} {
		t.Run(name, func(t *testing.T) {
			err := operation(context.Background())
			if err == nil || !strings.Contains(strings.ToLower(err.Error()), name) || errors.Unwrap(err) == nil {
				t.Fatalf("operation error = %v, want wrapped %q error", err, name)
			}
		})
	}
}

// Native execution and parser errors can contain SQL; the public message must not render them.
func TestRunnerErrorsHideSQLAndPreserveCauses(t *testing.T) {
	for _, tt := range []struct {
		name string
		sql  string
	}{
		{"execution", "-- +goose Up\nINSERT INTO private_sql_token VALUES (1);\n-- +goose Down\nSELECT 1;\n"},
		{"parser", "-- +goose Up\nSELECT 'private_sql_token'\n-- +goose Down\nSELECT 1;\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			runner := newRunner(t, startSQLiteSQL(t), fstest.MapFS{"sqlite/00001_private.sql": {Data: []byte(tt.sql)}})
			err := runner.Up(context.Background())
			if err == nil || !strings.Contains(err.Error(), "up") || strings.Contains(err.Error(), "private_sql_token") {
				t.Fatalf("Up() public error = %v", err)
			}
			if errors.Unwrap(err) == nil {
				t.Fatal("Up() discarded the original error")
			}
			if tt.name == "execution" {
				var native interface{ Code() int }
				if !errors.As(err, &native) || native.Code() != 1 {
					t.Fatalf("Up() discarded SQLite cause: %v", err)
				}
			}
		})
	}
}
