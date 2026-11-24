package migrate

import (
	"context"
	"errors"
	"time"

	"github.com/pressly/goose/v3"
)

// Status describes one SQL migration without exposing migration engine types.
type Status struct {
	// Version is the numeric version from the migration's filename.
	Version int64
	// Source is the migration's path relative to the selected directory.
	Source string
	// Applied reports whether the database records the migration as applied.
	Applied bool
	// AppliedAt is the recorded application time, or zero for pending migrations.
	AppliedAt time.Time
}

// Status returns independent migration status values ordered by version.
// Goose may create the metadata table and its initial version-zero row when
// metadata is missing. Use Checker for strictly read-only startup/readiness checks.
func (r *Runner) Status(ctx context.Context) ([]Status, error) {
	if ctx == nil {
		return nil, errors.New("migration status context is required")
	}
	items, err := r.provider.Status(ctx)
	if err != nil {
		return nil, operationError("get migration status failed", err)
	}
	statuses := make([]Status, len(items))
	for i, item := range items {
		statuses[i] = Status{
			Version:   item.Source.Version,
			Source:    item.Source.Path,
			Applied:   item.State == goose.StateApplied,
			AppliedAt: item.AppliedAt,
		}
	}
	return statuses, nil
}
