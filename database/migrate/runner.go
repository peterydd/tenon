// Package migrate provides explicit SQL migrations and read-only schema checks.
package migrate

import (
	"bufio"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"strings"

	"github.com/pressly/goose/v3"
	goosedb "github.com/pressly/goose/v3/database"
)

// Dialect identifies the database's SQL migration dialect.
type Dialect string

const (
	// DialectMySQL selects MySQL migrations.
	DialectMySQL Dialect = "mysql"
	// DialectPostgres selects PostgreSQL migrations.
	DialectPostgres Dialect = "postgres"
	// DialectSQLite selects SQLite migrations.
	DialectSQLite Dialect = "sqlite3"
)

// Runner applies SQL migrations explicitly using a caller-owned connection pool.
type Runner struct {
	db       *sql.DB
	provider *goose.Provider
	store    goosedb.StoreExtender
	versions []int64
}

// NewRunner validates reversible SQL migrations in directory and creates an
// instance-scoped provider. It neither applies migrations nor initializes
// database metadata. The caller retains ownership of db.
func NewRunner(db *sql.DB, dialect Dialect, migrations fs.FS, directory string) (*Runner, error) {
	if db == nil {
		return nil, errors.New("migration database is required")
	}
	if migrations == nil {
		return nil, errors.New("migration filesystem is required")
	}
	if !fs.ValidPath(directory) {
		return nil, errors.New("migration directory must be a nonempty valid filesystem path")
	}
	var gooseDialect goose.Dialect
	switch dialect {
	case DialectMySQL:
		gooseDialect = goose.DialectMySQL
	case DialectPostgres:
		gooseDialect = goose.DialectPostgres
	case DialectSQLite:
		gooseDialect = goose.DialectSQLite3
	default:
		return nil, errors.New("migration dialect must be mysql, postgres or sqlite3")
	}
	subFS, err := fs.Sub(migrations, directory)
	if err != nil {
		return nil, operationError("select migration directory", err)
	}
	if err := validateMigrations(subFS); err != nil {
		return nil, err
	}
	goFiles, err := fs.Glob(subFS, "*.go")
	if err != nil {
		return nil, operationError("list non-SQL migration sources", err)
	}
	provider, err := goose.NewProvider(gooseDialect, db, subFS,
		goose.WithDisableGlobalRegistry(true),
		goose.WithExcludeNames(goFiles),
		goose.WithLogger(goose.NopLogger()),
	)
	if err != nil {
		return nil, operationError("initialize migration provider", err)
	}
	store, err := goosedb.NewStore(gooseDialect, goose.DefaultTablename)
	if err != nil {
		return nil, operationError("initialize schema metadata store", err)
	}
	readStore, ok := store.(goosedb.StoreExtender)
	if !ok {
		return nil, errors.New("schema metadata store must support read-only table inspection")
	}
	sources := provider.ListSources()
	versions := make([]int64, len(sources))
	for i, source := range sources {
		versions[i] = source.Version
	}
	return &Runner{db: db, provider: provider, store: readStore, versions: versions}, nil
}

func validateMigrations(migrations fs.FS) error {
	var count int
	err := fs.WalkDir(migrations, ".", func(name string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return operationError("walk migration filesystem", walkErr)
		}
		if entry.IsDir() || path.Ext(name) != ".sql" {
			return nil
		}
		count++
		return validateMigration(migrations, name)
	})
	if err != nil {
		return err
	}
	if count == 0 {
		return errors.New("migration directory must contain SQL migrations")
	}
	return nil
}

func validateMigration(migrations fs.FS, name string) (retErr error) {
	file, err := migrations.Open(name)
	if err != nil {
		return operationError("open SQL migration", err)
	}
	defer func() {
		if err := file.Close(); err != nil {
			retErr = errors.Join(retErr, operationError("close SQL migration", err))
		}
	}()
	var upCount, downCount, upLine, downLine, line int
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line++
		switch strings.TrimSpace(scanner.Text()) {
		case "-- +goose Up":
			upCount++
			upLine = line
		case "-- +goose Down":
			downCount++
			downLine = line
		}
	}
	if err := scanner.Err(); err != nil {
		return operationError("read SQL migration", err)
	}
	if upCount != 1 || downCount != 1 || upLine >= downLine {
		return fmt.Errorf("migration %q must contain exactly one Up marker followed by exactly one Down marker", name)
	}
	return nil
}

// Up applies every pending migration with the caller's context.
func (r *Runner) Up(ctx context.Context) error {
	if ctx == nil {
		return errors.New("migration up context is required")
	}
	if _, err := r.provider.Up(ctx); err != nil {
		return operationError("migration up failed", err)
	}
	return nil
}

// DownOne rolls back the most recently applied migration.
func (r *Runner) DownOne(ctx context.Context) error {
	if ctx == nil {
		return errors.New("migration down one context is required")
	}
	if _, err := r.provider.Down(ctx); err != nil {
		return operationError("migration down one failed", err)
	}
	return nil
}

// DownTo rolls back migrations newer than version; zero rolls back all migrations.
func (r *Runner) DownTo(ctx context.Context, version int64) error {
	if ctx == nil {
		return errors.New("migration down to context is required")
	}
	if version < 0 {
		return errors.New("migration down to version must not be negative")
	}
	if _, err := r.provider.DownTo(ctx, version); err != nil {
		return operationError("migration down to failed", err)
	}
	return nil
}

// Version returns the highest migration version recorded in the database.
// Goose may create the metadata table and its initial version-zero row when
// metadata is missing. Use Checker for strictly read-only startup/readiness checks.
func (r *Runner) Version(ctx context.Context) (int64, error) {
	if ctx == nil {
		return 0, errors.New("migration version context is required")
	}
	version, err := r.provider.GetDBVersion(ctx)
	if err != nil {
		return version, operationError("get migration version failed", err)
	}
	return version, nil
}

// safeOperationError keeps SQL and native messages out of public error text while
// preserving the original cause for errors.Is and errors.As.
type safeOperationError struct {
	operation string
	cause     error
}

func (e *safeOperationError) Error() string { return e.operation }
func (e *safeOperationError) Unwrap() error { return e.cause }

func operationError(operation string, cause error) error {
	return &safeOperationError{operation: operation, cause: cause}
}
