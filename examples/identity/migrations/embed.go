// Package migrations exposes the Identity SQL migrations for each supported dialect.
package migrations

import "embed"

// FS contains the MySQL, PostgreSQL, and SQLite Identity migrations.
//
//go:embed mysql/*.sql postgres/*.sql sqlite/*.sql
var FS embed.FS
