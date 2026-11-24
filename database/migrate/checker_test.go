package migrate_test

import (
	"context"
	"database/sql"
	"errors"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/peterydd/tenon/app"
	"github.com/peterydd/tenon/database/migrate"
)

func newChecker(t *testing.T, runner *migrate.Runner) *migrate.Checker {
	t.Helper()
	checker, err := migrate.NewChecker(runner)
	if err != nil {
		t.Fatal(err)
	}
	var _ app.Component = checker
	return checker
}

// Accepting absent runners would defer a configuration error until application startup.
func TestCheckerRejectsNilRunner(t *testing.T) {
	if checker, err := migrate.NewChecker(nil); err == nil || checker != nil {
		t.Fatalf("NewChecker(nil) = %v, %v", checker, err)
	}
}

// Goose's inspection methods initialize metadata; checking first must leave pristine schemas intact.
func TestCheckerDoesNotInitializeMetadata(t *testing.T) {
	db := startSQLiteSQL(t)
	checker := newChecker(t, newRunner(t, db, migrationFS()))
	for _, operation := range []func(context.Context) error{checker.Check, checker.Start} {
		if err := operation(context.Background()); err == nil || !strings.Contains(err.Error(), "metadata") {
			t.Fatalf("check without metadata error = %v", err)
		}
	}
	if tableCount(t, db, "goose_db_version") != 0 || tableCount(t, db, "widgets") != 0 {
		t.Fatal("checker initialized metadata or applied migrations")
	}
}

// Skipping version comparison could start old binaries or serve against unapplied schemas.
func TestCheckerRejectsBehindAndAheadSchema(t *testing.T) {
	db := startSQLiteSQL(t)
	runner := newRunner(t, db, migrationFS())
	checker := newChecker(t, runner)
	ctx := context.Background()
	if _, err := runner.Version(ctx); err != nil {
		t.Fatal(err)
	}
	for name, operation := range map[string]func(context.Context) error{"Check": checker.Check, "Start": checker.Start} {
		t.Run(name+" behind", func(t *testing.T) {
			if err := operation(ctx); err == nil || !strings.Contains(err.Error(), "behind") {
				t.Fatalf("operation error = %v, want schema behind", err)
			}
		})
	}
	if got := tableCount(t, db, "widgets"); got != 0 {
		t.Fatalf("checker applied a migration: widgets count = %d", got)
	}
	if err := runner.Up(ctx); err != nil {
		t.Fatal(err)
	}
	if err := checker.Check(ctx); err != nil {
		t.Fatalf("Check after Up = %v", err)
	}
	if err := checker.Start(ctx); err != nil {
		t.Fatalf("Start after Up = %v", err)
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO goose_db_version (version_id, is_applied) VALUES (999, 1)"); err != nil {
		t.Fatal(err)
	}
	for name, operation := range map[string]func(context.Context) error{"Check": checker.Check, "Start": checker.Start} {
		t.Run(name+" ahead", func(t *testing.T) {
			if err := operation(ctx); err == nil || !strings.Contains(err.Error(), "ahead") {
				t.Fatalf("operation error = %v, want schema ahead", err)
			}
		})
	}
	if version, err := runner.Version(ctx); err != nil || version != 999 {
		t.Fatalf("checker changed metadata: Version() = %d, %v", version, err)
	}
}

// Comparing only the maximum version would miss an unapplied migration below the current version.
func TestCheckerRejectsOutOfOrderPendingMigrations(t *testing.T) {
	db := startSQLiteSQL(t)
	migrations := migrationFS()
	migrations["sqlite/00003_gadgets.sql"] = &fstest.MapFile{Data: []byte(gadgetsSQL)}
	runner := newRunner(t, db, migrations)
	ctx := context.Background()
	if err := runner.Up(ctx); err != nil {
		t.Fatal(err)
	}
	migrations["sqlite/00002_missing.sql"] = &fstest.MapFile{Data: []byte(`-- +goose Up
CREATE TABLE missing (id INTEGER PRIMARY KEY);
-- +goose Down
DROP TABLE missing;
`)}
	checker := newChecker(t, newRunner(t, db, migrations))
	err := checker.Check(ctx)
	if err == nil || (!strings.Contains(err.Error(), "pending") && !strings.Contains(err.Error(), "out-of-order")) || errors.Unwrap(err) == nil {
		t.Fatalf("Check() = %v, want wrapped pending/out-of-order error", err)
	}
	if tableCount(t, db, "missing") != 0 {
		t.Fatal("checker applied the out-of-order migration")
	}
	var count int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM goose_db_version WHERE version_id = 2").Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatal("checker marked the pending migration applied")
	}
}

// Checking only source-to-history membership accepts a binary that silently
// dropped an applied migration below the current version. Rolled-back entries
// must remain exempt, and neither Check nor lifecycle Start may write metadata.
func TestCheckerRejectsAppliedMigrationsMissingFromSources(t *testing.T) {
	for _, rolledBack := range []bool{false, true} {
		name := "applied missing source"
		if rolledBack {
			name = "rolled back missing source"
		}
		t.Run(name, func(t *testing.T) {
			db := startSQLiteSQL(t)
			db.SetMaxOpenConns(1)
			migrations := migrationFS()
			migrations["sqlite/00002_second.sql"] = &fstest.MapFile{Data: []byte(`-- +goose Up
CREATE TABLE second (id INTEGER PRIMARY KEY);
-- +goose Down
DROP TABLE second;
`)}
			migrations["sqlite/00003_gadgets.sql"] = &fstest.MapFile{Data: []byte(gadgetsSQL)}
			ctx := context.Background()
			if err := newRunner(t, db, migrations).Up(ctx); err != nil {
				t.Fatal(err)
			}
			if rolledBack {
				if _, err := db.ExecContext(ctx, "INSERT INTO goose_db_version (version_id, is_applied) VALUES (2, 0)"); err != nil {
					t.Fatal(err)
				}
			}
			delete(migrations, "sqlite/00002_second.sql")
			checker := newChecker(t, newRunner(t, db, migrations))
			type metadataRow struct {
				id, version int64
				applied     bool
				timestamp   string
			}
			metadata := func() []metadataRow {
				t.Helper()
				rows, err := db.QueryContext(ctx, "SELECT id, version_id, is_applied, tstamp FROM goose_db_version ORDER BY id")
				if err != nil {
					t.Fatal(err)
				}
				defer rows.Close()
				var result []metadataRow
				for rows.Next() {
					var row metadataRow
					if err := rows.Scan(&row.id, &row.version, &row.applied, &row.timestamp); err != nil {
						t.Fatal(err)
					}
					result = append(result, row)
				}
				if err := rows.Err(); err != nil {
					t.Fatal(err)
				}
				return result
			}
			before := metadata()
			if _, err := db.ExecContext(ctx, "PRAGMA query_only = ON"); err != nil {
				t.Fatal(err)
			}
			for name, operation := range map[string]func(context.Context) error{"Check": checker.Check, "Start": checker.Start} {
				err := operation(ctx)
				if rolledBack {
					if err != nil {
						t.Errorf("%s rejected rolled-back history: %v", name, err)
					}
				} else if err == nil || !strings.Contains(err.Error(), "absent") || errors.Unwrap(err) == nil {
					t.Errorf("%s() = %v, want wrapped error for applied migration absent from sources", name, err)
				}
				if after := metadata(); !reflect.DeepEqual(before, after) {
					t.Errorf("%s changed migration metadata: before=%v after=%v", name, before, after)
				}
			}
		})
	}
}

// The newest history entry determines whether a version is applied; stale entries must not win.
func TestCheckerUsesLatestAppliedHistory(t *testing.T) {
	for _, tt := range []struct {
		name    string
		history string
		wantErr string
	}{
		{"latest rollback", "INSERT INTO goose_db_version (version_id, is_applied) VALUES (1, 0)", "behind"},
		{"latest reapply", "INSERT INTO goose_db_version (version_id, is_applied) VALUES (1, 0), (1, 1)", ""},
		{"unapplied higher version", "INSERT INTO goose_db_version (version_id, is_applied) VALUES (999, 0)", ""},
		{"missing zero", "DELETE FROM goose_db_version WHERE version_id = 0", "metadata"},
		{"unapplied zero", "INSERT INTO goose_db_version (version_id, is_applied) VALUES (0, 0)", "metadata"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			db := startSQLiteSQL(t)
			runner := newRunner(t, db, migrationFS())
			if err := runner.Up(context.Background()); err != nil {
				t.Fatal(err)
			}
			if _, err := db.ExecContext(context.Background(), tt.history); err != nil {
				t.Fatal(err)
			}
			err := newChecker(t, runner).Check(context.Background())
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("Check() = %v, want latest applied state to match", err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("Check() = %v, want %s failure", err, tt.wantErr)
			}
		})
	}
}

// Applying migrations or writing metadata during a check fails on a read-only handle.
func TestCheckerWorksWithReadOnlyDatabase(t *testing.T) {
	db := startSQLiteSQL(t)
	runner := newRunner(t, db, migrationFS())
	ctx := context.Background()
	if err := runner.Up(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, "PRAGMA query_only = ON"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = db.ExecContext(context.Background(), "PRAGMA query_only = OFF") })
	checker := newChecker(t, newRunner(t, db, migrationFS()))
	if err := checker.Start(ctx); err != nil {
		t.Fatalf("read-only Start() = %v", err)
	}
}

// Swallowing metadata errors or losing cancellation would make failed checks look healthy.
func TestCheckerReportsMetadataErrorsAndInvalidContexts(t *testing.T) {
	for _, tt := range []struct {
		name  string
		alter func(*testing.T, *sql.DB, *migrate.Runner)
	}{
		{"closed database", func(t *testing.T, db *sql.DB, _ *migrate.Runner) {
			if err := db.Close(); err != nil {
				t.Fatal(err)
			}
		}},
		{"missing version zero", func(t *testing.T, db *sql.DB, runner *migrate.Runner) {
			if _, err := runner.Version(context.Background()); err != nil {
				t.Fatal(err)
			}
			if _, err := db.ExecContext(context.Background(), "DELETE FROM goose_db_version"); err != nil {
				t.Fatal(err)
			}
		}},
		{"unreadable metadata", func(t *testing.T, db *sql.DB, runner *migrate.Runner) {
			if err := runner.Up(context.Background()); err != nil {
				t.Fatal(err)
			}
			if _, err := db.ExecContext(context.Background(), "DROP TABLE goose_db_version"); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			db := startSQLiteSQL(t)
			runner := newRunner(t, db, migrationFS())
			checker := newChecker(t, runner)
			tt.alter(t, db, runner)
			for _, operation := range []func(context.Context) error{checker.Check, checker.Start} {
				if err := operation(context.Background()); err == nil || !strings.Contains(err.Error(), "metadata") || errors.Unwrap(err) == nil {
					t.Fatalf("metadata check error = %v", err)
				}
			}
		})
	}
	checker := newChecker(t, newRunner(t, startSQLiteSQL(t), migrationFS()))
	for _, operation := range []func(context.Context) error{checker.Check, checker.Start} {
		if err := operation(nil); err == nil {
			t.Fatal("checker accepted nil context")
		}
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if err := operation(ctx); !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled check error = %v", err)
		}
	}
}

// Rendering native metadata errors could leak SQL or identifiers through health responses.
func TestCheckerMetadataErrorsAreSafeAndPreserveCauses(t *testing.T) {
	db := startSQLiteSQL(t)
	checker := newChecker(t, newRunner(t, db, migrationFS()))
	if _, err := db.ExecContext(context.Background(), "CREATE TABLE goose_db_version (version_id INTEGER NOT NULL)"); err != nil {
		t.Fatal(err)
	}
	err := checker.Check(context.Background())
	if err == nil || strings.Contains(err.Error(), "no such table") || strings.Contains(err.Error(), "goose_db_version") {
		t.Fatalf("Check() public error = %v", err)
	}
	var native interface{ Code() int }
	if !errors.As(err, &native) || native.Code() != 1 {
		t.Fatalf("Check() discarded native metadata error: %v", err)
	}
}

// A lifecycle Stop that closes the caller-owned DB would break subsequent migration operations.
func TestCheckerStopLeavesDatabaseAvailable(t *testing.T) {
	db := startSQLiteSQL(t)
	checker := newChecker(t, newRunner(t, db, migrationFS()))
	if checker.Name() != "database-schema" {
		t.Fatalf("checker component name = %q", checker.Name())
	}
	if err := checker.Stop(nil); err != nil {
		t.Fatalf("Stop(nil) = %v", err)
	}
	if err := checker.Stop(context.Background()); err != nil {
		t.Fatalf("Stop() = %v", err)
	}
	if err := db.PingContext(context.Background()); err != nil {
		t.Fatalf("Stop closed the database: %v", err)
	}
}
