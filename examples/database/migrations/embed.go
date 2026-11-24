// Package migrations exposes the example's dialect-specific SQL migrations.
package migrations

import "embed"

// FS contains the MySQL, PostgreSQL, and SQLite migration directories.
//
//go:embed mysql/*.sql postgres/*.sql sqlite/*.sql
var FS embed.FS
