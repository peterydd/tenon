package migrate_test

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/peterydd/tenon/database/migrate"
)

// Provider inspection would create app.goose_db_version after reading public's table via search_path.
func TestCheckerPostgresSearchPathDoesNotCreateMetadata(t *testing.T) {
	boundary := &postgresSchemaBoundary{}
	db := sql.OpenDB(postgresSchemaConnector{boundary})
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	runner, err := migrate.NewRunner(db, migrate.DialectPostgres, migrationFS(), "sqlite")
	if err != nil {
		t.Fatal(err)
	}
	err = newChecker(t, runner).Check(context.Background())
	if len(boundary.mutations) != 0 {
		t.Fatalf("Check mutated the current schema: %v", boundary.mutations)
	}
	if err == nil || !strings.Contains(err.Error(), "metadata") {
		t.Fatalf("Check() = %v, want missing current-schema metadata", err)
	}
	if len(boundary.queries) != 1 {
		t.Fatalf("Check queries = %v, want only current-schema existence inspection", boundary.queries)
	}
	query := boundary.queries[0]
	if !strings.Contains(query, "FROM pg_tables") || !strings.Contains(query, "schemaname = current_schema()") || !strings.Contains(query, "tablename = 'goose_db_version'") {
		t.Fatalf("TableExists query does not use the PostgreSQL current schema: %q", query)
	}
}

// The boundary models search_path=app,public with metadata only in public. It
// records every SQL side effect while executing the real Goose dialect/store.
type postgresSchemaBoundary struct {
	queries      []string
	mutations    []string
	createdInApp bool
}

type postgresSchemaConnector struct{ boundary *postgresSchemaBoundary }

func (c postgresSchemaConnector) Connect(context.Context) (driver.Conn, error) {
	return postgresSchemaConn{c.boundary}, nil
}

func (c postgresSchemaConnector) Driver() driver.Driver { return postgresSchemaDriver{c.boundary} }

type postgresSchemaDriver struct{ boundary *postgresSchemaBoundary }

func (d postgresSchemaDriver) Open(string) (driver.Conn, error) {
	return postgresSchemaConn{d.boundary}, nil
}

type postgresSchemaConn struct{ boundary *postgresSchemaBoundary }

func (c postgresSchemaConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("unexpected prepared statement")
}

func (c postgresSchemaConn) Close() error { return nil }

func (c postgresSchemaConn) Begin() (driver.Tx, error) {
	c.boundary.mutations = append(c.boundary.mutations, "BEGIN")
	return postgresSchemaTx{c.boundary}, nil
}

func (c postgresSchemaConn) QueryContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Rows, error) {
	c.boundary.queries = append(c.boundary.queries, query)
	normalized := strings.ToLower(strings.Join(strings.Fields(query), " "))
	switch {
	case strings.Contains(normalized, "from pg_tables"):
		return &postgresSchemaRows{columns: []string{"exists"}, values: [][]driver.Value{{c.boundary.createdInApp}}}, nil
	case normalized == "select version_id from goose_db_version limit 1":
		return &postgresSchemaRows{columns: []string{"version_id"}, values: [][]driver.Value{{int64(1)}}}, nil
	case normalized == "select max(version_id) from goose_db_version":
		version := int64(1)
		if c.boundary.createdInApp {
			version = 0
		}
		return &postgresSchemaRows{columns: []string{"max"}, values: [][]driver.Value{{version}}}, nil
	default:
		return nil, errors.New("unexpected PostgreSQL schema query")
	}
}

func (c postgresSchemaConn) ExecContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Result, error) {
	c.boundary.mutations = append(c.boundary.mutations, query)
	if strings.HasPrefix(query, "CREATE TABLE goose_db_version") {
		c.boundary.createdInApp = true
	}
	return driver.RowsAffected(1), nil
}

type postgresSchemaTx struct{ boundary *postgresSchemaBoundary }

func (t postgresSchemaTx) Commit() error {
	t.boundary.mutations = append(t.boundary.mutations, "COMMIT")
	return nil
}

func (t postgresSchemaTx) Rollback() error {
	t.boundary.mutations = append(t.boundary.mutations, "ROLLBACK")
	return nil
}

type postgresSchemaRows struct {
	columns []string
	values  [][]driver.Value
}

func (r *postgresSchemaRows) Columns() []string { return r.columns }
func (r *postgresSchemaRows) Close() error      { return nil }

func (r *postgresSchemaRows) Next(values []driver.Value) error {
	if len(r.values) == 0 {
		return io.EOF
	}
	copy(values, r.values[0])
	r.values = r.values[1:]
	return nil
}
