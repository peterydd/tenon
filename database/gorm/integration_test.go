//go:build integration

package gormdb_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	gormdb "github.com/peterydd/tenon/database/gorm"
	tenonprom "github.com/peterydd/tenon/observability/prometheus"
	"github.com/testcontainers/testcontainers-go"
	tcmysql "github.com/testcontainers/testcontainers-go/modules/mysql"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

type databaseContract struct {
	dialector      gorm.Dialector
	dialect        string
	createParents  string
	createChildren string
}

// Reporting a PostgreSQL parser error directly can expose passwords written
// with valid whitespace around the key/value delimiter.
func TestExternalPostgresDialectorRejectsInvalidDSNSafely(t *testing.T) {
	const secret = "credential-sentinel"
	dialector, err := externalPostgresDialector("host=127.0.0.1 port=invalid user=tenon password = " + secret + " dbname=tenon sslmode=disable")
	if err == nil || dialector != nil {
		t.Fatalf("externalPostgresDialector() = %v, %v; want safe validation error", dialector, err)
	}
	if strings.Contains(err.Error(), secret) {
		t.Fatalf("externalPostgresDialector() leaked credentials: %v", err)
	}
}

// Real drivers must preserve lifecycle, transaction, error and observability contracts.
func TestDatabaseIntegration(t *testing.T) {
	for _, dialect := range []string{"mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			contract := databaseContract{
				dialector:      integrationDialector(t, dialect),
				dialect:        dialect,
				createParents:  `CREATE TABLE contract_parents (id BIGINT PRIMARY KEY, code VARCHAR(64) NOT NULL UNIQUE)`,
				createChildren: `CREATE TABLE contract_children (id BIGINT PRIMARY KEY, parent_id BIGINT NOT NULL, FOREIGN KEY (parent_id) REFERENCES contract_parents(id))`,
			}
			if dialect == "mysql" {
				contract.createParents += " ENGINE=InnoDB"
				contract.createChildren += " ENGINE=InnoDB"
			}
			runDatabaseContract(t, contract)
		})
	}
}

func integrationDialector(t *testing.T, dialect string) gorm.Dialector {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	switch dialect {
	case "mysql":
		if dsn := os.Getenv("TENON_TEST_MYSQL_DSN"); dsn != "" {
			return mysql.New(mysql.Config{DSN: dsn, SkipInitializeWithVersion: true})
		}
		container, err := tcmysql.Run(ctx, "mysql:8.4", tcmysql.WithDatabase("tenon"), tcmysql.WithUsername("tenon"), tcmysql.WithPassword("tenon"))
		testcontainers.CleanupContainer(t, container)
		if err != nil {
			t.Fatal(err)
		}
		dsn, err := container.ConnectionString(ctx, "parseTime=true")
		if err != nil {
			t.Fatal(err)
		}
		return mysql.New(mysql.Config{DSN: dsn, SkipInitializeWithVersion: true})
	case "postgres":
		if dsn := os.Getenv("TENON_TEST_POSTGRES_DSN"); dsn != "" {
			dialector, err := externalPostgresDialector(dsn)
			if err != nil {
				t.Fatal(err)
			}
			return dialector
		}
		container, err := tcpostgres.Run(ctx, "postgres:17-alpine", tcpostgres.WithDatabase("tenon"), tcpostgres.WithUsername("tenon"), tcpostgres.WithPassword("tenon"), tcpostgres.BasicWaitStrategies())
		testcontainers.CleanupContainer(t, container)
		if err != nil {
			t.Fatal(err)
		}
		dsn, err := container.ConnectionString(ctx, "sslmode=disable")
		if err != nil {
			t.Fatal(err)
		}
		return postgres.Open(dsn)
	default:
		t.Fatalf("unsupported integration dialect %q", dialect)
		return nil
	}
}

func externalPostgresDialector(dsn string) (gorm.Dialector, error) {
	if _, err := pgx.ParseConfig(dsn); err != nil {
		return nil, errors.New("TENON_TEST_POSTGRES_DSN is invalid")
	}
	return postgres.Open(dsn), nil
}

func startDatabase(t *testing.T, database *gormdb.Database) {
	t.Helper()
	t.Cleanup(func() {
		if err := database.Stop(context.Background()); err != nil {
			t.Errorf("cleanup database: %v", err)
		}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := database.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if err := database.HealthCheck(ctx); err != nil {
		t.Fatal(err)
	}
}

func runDatabaseContract(t *testing.T, contract databaseContract) {
	t.Helper()
	exporter := tracetest.NewInMemoryExporter()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter))
	t.Cleanup(func() { _ = provider.Shutdown(context.Background()) })
	database, err := gormdb.New(contract.dialector, gormdb.Config{Name: "integration", MaxOpenConns: 4, MaxIdleConns: 2},
		gormdb.WithTracerProvider(provider), gormdb.WithoutSlowQueryLog())
	if err != nil {
		t.Fatal(err)
	}
	startDatabase(t, database)
	if database.SQL().Stats().MaxOpenConnections != 4 {
		t.Fatalf("MaxOpenConnections = %d", database.SQL().Stats().MaxOpenConnections)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	db := database.GORM().WithContext(ctx)
	for _, statement := range []string{contract.createParents, contract.createChildren} {
		if err := db.Exec(statement).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := gormdb.WithTransaction(ctx, db, nil, func(tx *gorm.DB) error {
		return tx.Exec(`INSERT INTO contract_parents (id, code) VALUES (?, ?)`, 1, "alpha").Error
	}); err != nil {
		t.Fatal(err)
	}
	rollback := errors.New("rollback")
	if err := gormdb.WithTransaction(ctx, db, nil, func(tx *gorm.DB) error {
		if err := tx.Exec(`INSERT INTO contract_parents (id, code) VALUES (?, ?)`, 2, "beta").Error; err != nil {
			return err
		}
		return rollback
	}); !errors.Is(err, rollback) {
		t.Fatalf("rollback error = %v", err)
	}
	var count int64
	if err := db.Table("contract_parents").Count(&count).Error; err != nil || count != 1 {
		t.Fatalf("parent count = %d, err = %v", count, err)
	}
	var code string
	if err := db.Raw(`SELECT code FROM contract_parents WHERE id = ?`, 1).Scan(&code).Error; err != nil || code != "alpha" {
		t.Fatalf("committed code = %q, err = %v", code, err)
	}
	duplicateErr := db.Exec(`INSERT INTO contract_parents (id, code) VALUES (?, ?)`, 3, "alpha").Error
	if got := gormdb.Classify(duplicateErr); got != gormdb.ErrorUniqueViolation {
		t.Fatalf("duplicate classification = %q, err = %v", got, duplicateErr)
	}
	foreignKeyErr := db.Exec(`INSERT INTO contract_children (id, parent_id) VALUES (?, ?)`, 1, 999).Error
	if got := gormdb.Classify(foreignKeyErr); got != gormdb.ErrorForeignKeyViolation {
		t.Fatalf("foreign-key classification = %q, err = %v", got, foreignKeyErr)
	}
	var missing struct{ ID int64 }
	notFoundErr := db.Table("contract_parents").First(&missing, "id = ?", 999).Error
	if got := gormdb.Classify(notFoundErr); got != gormdb.ErrorNotFound {
		t.Fatalf("not-found classification = %q, err = %v", got, notFoundErr)
	}
	spans := exporter.GetSpans()
	if len(spans) == 0 {
		t.Fatal("database spans missing")
	}
	for _, secret := range []string{"alpha", "beta", "INSERT INTO", "CREATE TABLE", "SELECT code FROM", duplicateErr.Error(), foreignKeyErr.Error()} {
		if strings.Contains(fmt.Sprint(spans), secret) {
			t.Fatalf("database spans contain query data %q: %#v", secret, spans)
		}
	}
	sawInsert, sawUnique := false, false
	for _, span := range spans {
		for _, attr := range span.Attributes {
			if string(attr.Key) == "db.query.text" && attr.Value.AsString() == "INSERT" {
				sawInsert = true
			}
			if string(attr.Key) == "error.type" && attr.Value.AsString() == "unique_violation" {
				sawUnique = true
			}
		}
	}
	if !sawInsert || !sawUnique {
		t.Fatalf("spans lost sanitized operation or native error classification: %#v", spans)
	}
	collector, err := tenonprom.NewDBStatsCollector("integration", contract.dialect, database.SQL())
	if err != nil {
		t.Fatal(err)
	}
	metrics, err := tenonprom.NewHTTPMetrics()
	if err != nil {
		t.Fatal(err)
	}
	if err := metrics.Register(collector); err != nil {
		t.Fatal(err)
	}
	recorder := httptest.NewRecorder()
	metrics.Handler().ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	wantMetric := `tenon_database_connections_max{database="integration",dialect="` + contract.dialect + `"} 4`
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), wantMetric) {
		t.Fatalf("database metrics code=%d body=%s", recorder.Code, recorder.Body.String())
	}
	t.Run("retryable", func(t *testing.T) {
		if contract.dialect == "mysql" {
			runMySQLDeadlockContract(t, database.SQL())
		} else {
			runPostgresSerializationContract(t, database.SQL())
		}
	})
	if err := database.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	if err := database.Stop(ctx); err != nil {
		t.Fatalf("second Stop() = %v", err)
	}
	pingCtx, pingCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer pingCancel()
	if err := database.SQL().PingContext(pingCtx); err == nil {
		t.Fatal("PingContext succeeded after Stop")
	}
}

// Removing MySQL deadlock classification must fail on an actual InnoDB victim.
func runMySQLDeadlockContract(t *testing.T, db *sql.DB) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for _, statement := range []string{
		`CREATE TABLE contract_counters (id BIGINT PRIMARY KEY, value BIGINT NOT NULL) ENGINE=InnoDB`,
		`INSERT INTO contract_counters (id, value) VALUES (1, 0), (2, 0)`,
	} {
		if _, err := db.ExecContext(ctx, statement); err != nil {
			t.Fatal(err)
		}
	}
	a := beginIntegrationTx(t, ctx, db, nil)
	b := beginIntegrationTx(t, ctx, db, nil)
	// Acquire different row locks before either cross-update is allowed to run.
	if _, err := a.ExecContext(ctx, `UPDATE contract_counters SET value = value + 1 WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	if _, err := b.ExecContext(ctx, `UPDATE contract_counters SET value = value + 1 WHERE id = 2`); err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	results := make(chan error, 2)
	for _, work := range []struct {
		tx      *sql.Tx
		otherID int
	}{{a, 2}, {b, 1}} {
		go func(tx *sql.Tx, otherID int) {
			select {
			case <-start:
			case <-ctx.Done():
				results <- ctx.Err()
				return
			}
			_, err := tx.ExecContext(ctx, `UPDATE contract_counters SET value = value + 1 WHERE id = ?`, otherID)
			if err != nil {
				_ = tx.Rollback()
			} else {
				err = tx.Commit()
			}
			results <- err
		}(work.tx, work.otherID)
	}
	close(start)
	first, second := receiveIntegrationResult(t, ctx, results), receiveIntegrationResult(t, ctx, results)
	if !((first == nil && gormdb.Classify(second) == gormdb.ErrorRetryable) || (second == nil && gormdb.Classify(first) == gormdb.ErrorRetryable)) {
		t.Fatalf("deadlock outcomes = %v / %v, want one commit and one retryable victim", first, second)
	}
}

// SSI detects write skew at commit; same-row updates would instead fail during UPDATE.
func runPostgresSerializationContract(t *testing.T, db *sql.DB) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for _, statement := range []string{
		`CREATE TABLE contract_counters (id BIGINT PRIMARY KEY, value BIGINT NOT NULL)`,
		`INSERT INTO contract_counters (id, value) VALUES (1, 0), (2, 0)`,
	} {
		if _, err := db.ExecContext(ctx, statement); err != nil {
			t.Fatal(err)
		}
	}
	a := beginIntegrationTx(t, ctx, db, &sql.TxOptions{Isolation: sql.LevelSerializable})
	b := beginIntegrationTx(t, ctx, db, &sql.TxOptions{Isolation: sql.LevelSerializable})
	// Both snapshots observe the same aggregate counter before either row changes.
	for _, tx := range []*sql.Tx{a, b} {
		var counter int64
		if err := tx.QueryRowContext(ctx, `SELECT SUM(value) FROM contract_counters`).Scan(&counter); err != nil || counter != 0 {
			t.Fatalf("initial counter = %d, err = %v", counter, err)
		}
	}
	updated := make(chan error, 2)
	commitA, commitB := make(chan struct{}), make(chan struct{})
	resultA, resultB := make(chan error, 1), make(chan error, 1)
	for _, work := range []struct {
		tx     *sql.Tx
		id     int
		commit <-chan struct{}
		result chan<- error
	}{
		{a, 1, commitA, resultA}, {b, 2, commitB, resultB},
	} {
		go func(tx *sql.Tx, id int, commit <-chan struct{}, result chan<- error) {
			_, err := tx.ExecContext(ctx, `UPDATE contract_counters SET value = value + 1 WHERE id = $1`, id)
			updated <- err
			if err != nil {
				_ = tx.Rollback()
				return
			}
			select {
			case <-commit:
				result <- tx.Commit()
			case <-ctx.Done():
				_ = tx.Rollback()
				result <- ctx.Err()
			}
		}(work.tx, work.id, work.commit, work.result)
	}
	for range 2 {
		if err := receiveIntegrationResult(t, ctx, updated); err != nil {
			t.Fatalf("serializable UPDATE failed before commit: %v", err)
		}
	}
	close(commitA)
	if err := receiveIntegrationResult(t, ctx, resultA); err != nil {
		t.Fatalf("first serializable commit = %v, want success", err)
	}
	close(commitB)
	if err := receiveIntegrationResult(t, ctx, resultB); gormdb.Classify(err) != gormdb.ErrorRetryable {
		t.Fatalf("second serializable commit = %v, classification = %q, want retryable", err, gormdb.Classify(err))
	}
}

func beginIntegrationTx(t *testing.T, ctx context.Context, db *sql.DB, opts *sql.TxOptions) *sql.Tx {
	t.Helper()
	tx, err := db.BeginTx(ctx, opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tx.Rollback() })
	return tx
}

func receiveIntegrationResult(t *testing.T, ctx context.Context, results <-chan error) error {
	t.Helper()
	select {
	case err := <-results:
		return err
	case <-ctx.Done():
		t.Fatalf("integration operation exceeded five-second deadline: %v", ctx.Err())
		return ctx.Err()
	}
}
