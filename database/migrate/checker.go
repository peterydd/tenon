package migrate

import (
	"context"
	"errors"

	"github.com/peterydd/tenon/app"
)

// Checker verifies that existing database metadata matches the supplied migrations.
// It never applies migrations or initializes missing migration metadata.
type Checker struct {
	runner *Runner
}

var _ app.Component = (*Checker)(nil)

var (
	errSchemaBehind   = errors.New("current schema version is below the migration target")
	errSchemaAhead    = errors.New("current schema version is above the migration target")
	errSchemaPending  = errors.New("schema has unapplied migrations")
	errSchemaUnknown  = errors.New("schema has applied migrations absent from supplied sources")
	errSchemaMetadata = errors.New("migration metadata is missing or invalid")
)

// NewChecker constructs a schema checker for a non-nil migration runner.
func NewChecker(runner *Runner) (*Checker, error) {
	if runner == nil {
		return nil, errors.New("schema checker runner is required")
	}
	return &Checker{runner: runner}, nil
}

// Name returns the checker's application component name.
func (c *Checker) Name() string { return "database-schema" }

// Start verifies the schema before subsequent application components start.
func (c *Checker) Start(ctx context.Context) error { return c.Check(ctx) }

// Stop is a no-op; the caller retains ownership of the database connection pool.
func (c *Checker) Stop(context.Context) error { return nil }

// Check rejects inaccessible metadata, schema version mismatches, pending or
// out-of-order migrations, and applied versions absent from the supplied sources.
// All inspection uses the caller's context.
func (c *Checker) Check(ctx context.Context) error {
	if ctx == nil {
		return errors.New("schema check context is required")
	}
	// Provider inspection methods may initialize metadata. Use the dialect
	// store directly so schema checks can only inspect existing metadata.
	exists, err := c.runner.store.TableExists(ctx, c.runner.db)
	if err != nil && !errors.Is(err, errors.ErrUnsupported) {
		return operationError("check schema metadata failed", err)
	}
	if err == nil && !exists {
		return operationError("schema migration metadata is missing", errSchemaMetadata)
	}
	// SQLite has no optimized TableExists implementation. Listing existing
	// history remains read-only and reports missing or unreadable metadata.
	history, err := c.runner.store.ListMigrations(ctx, c.runner.db)
	if err != nil {
		return operationError("read schema migration metadata failed", err)
	}
	// Store history is ordered newest first. A later rollback or reapplication
	// replaces the state of that version in all older entries.
	applied := make(map[int64]bool, len(history))
	for _, item := range history {
		if _, seen := applied[item.Version]; !seen {
			applied[item.Version] = item.IsApplied
		}
	}
	if !applied[0] {
		return operationError("schema migration metadata has no applied version zero", errSchemaMetadata)
	}
	var current int64
	for version, isApplied := range applied {
		if isApplied && version > current {
			current = version
		}
	}
	target := c.runner.versions[len(c.runner.versions)-1]
	if current < target {
		return operationError("database schema is behind migrations", errSchemaBehind)
	}
	if current > target {
		return operationError("database schema is ahead of migrations", errSchemaAhead)
	}
	sources := make(map[int64]struct{}, len(c.runner.versions))
	for _, version := range c.runner.versions {
		sources[version] = struct{}{}
		if !applied[version] {
			return operationError("database schema has pending or out-of-order migrations", errSchemaPending)
		}
	}
	for version, isApplied := range applied {
		if version == 0 || !isApplied {
			continue
		}
		if _, exists := sources[version]; !exists {
			return operationError("database schema has applied migrations absent from sources", errSchemaUnknown)
		}
	}
	return nil
}
