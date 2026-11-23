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
	errSchemaBehind  = errors.New("current schema version is below the migration target")
	errSchemaAhead   = errors.New("current schema version is above the migration target")
	errSchemaPending = errors.New("schema has unapplied migrations")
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

// Check rejects inaccessible metadata, schema version mismatches, and pending or
// out-of-order migrations. All inspection uses the caller's context.
func (c *Checker) Check(ctx context.Context) error {
	if ctx == nil {
		return errors.New("schema check context is required")
	}
	// Goose initializes missing metadata even in its inspection methods. Fail
	// before invoking those methods when the metadata table cannot be read.
	rows, err := c.runner.db.QueryContext(ctx, "SELECT version_id FROM goose_db_version LIMIT 1")
	if err != nil {
		return operationError("check schema metadata failed", err)
	}
	for rows.Next() {
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return operationError("read schema metadata failed", err)
	}
	current, target, err := c.runner.provider.GetVersions(ctx)
	if err != nil {
		return operationError("read schema metadata versions failed", err)
	}
	if current < target {
		return operationError("database schema is behind migrations", errSchemaBehind)
	}
	if current > target {
		return operationError("database schema is ahead of migrations", errSchemaAhead)
	}
	pending, err := c.runner.provider.HasPending(ctx)
	if err != nil {
		return operationError("check schema pending or out-of-order migrations failed", err)
	}
	if pending {
		return operationError("database schema has pending migrations", errSchemaPending)
	}
	return nil
}
