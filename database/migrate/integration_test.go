//go:build integration

package migrate_test

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/jackc/pgx/v5"
	gormdb "github.com/peterydd/tenon/database/gorm"
	"github.com/peterydd/tenon/database/migrate"
	"github.com/testcontainers/testcontainers-go"
	tcmysql "github.com/testcontainers/testcontainers-go/modules/mysql"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

//go:embed testdata/integration/*/*.sql
var integrationMigrations embed.FS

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

// Wrong dialect selection, implicit schema changes in Check, or broken Down DDL
// must fail against each real server, using its own reversible SQL fixture.
func TestMigrationIntegration(t *testing.T) {
	for _, dialect := range []migrate.Dialect{migrate.DialectMySQL, migrate.DialectPostgres} {
		t.Run(string(dialect), func(t *testing.T) {
			database, err := gormdb.New(integrationDialector(t, dialect), gormdb.Config{Name: "migrations"}, gormdb.WithoutSlowQueryLog())
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := database.Stop(context.Background()); err != nil {
					t.Errorf("cleanup database: %v", err)
				}
			})
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			if err := database.Start(ctx); err != nil {
				t.Fatal(err)
			}
			if err := resetMigrationIntegrationSchema(ctx, database.GORM()); err != nil {
				t.Fatalf("reset migration test schema: %v", err)
			}
			runner, err := migrate.NewRunner(database.SQL(), dialect, integrationMigrations, "testdata/integration/"+string(dialect))
			if err != nil {
				t.Fatal(err)
			}
			checker, err := migrate.NewChecker(runner)
			if err != nil {
				t.Fatal(err)
			}
			if err := checker.Check(ctx); err == nil {
				t.Fatal("Check accepted missing migration metadata")
			}
			for _, table := range []string{"goose_db_version", "contract_parents", "contract_children"} {
				assertIntegrationTable(t, ctx, database.GORM(), dialect, table, 0)
			}
			// Version initializes only Goose metadata; the migration remains pending.
			if version, err := runner.Version(ctx); err != nil || version != 0 {
				t.Fatalf("initial Version = %d, err = %v", version, err)
			}
			if err := checker.Check(ctx); err == nil {
				t.Fatal("Check accepted a pending migration")
			}
			if err := runner.Up(ctx); err != nil {
				t.Fatal(err)
			}
			if version, err := runner.Version(ctx); err != nil || version != 1 {
				t.Fatalf("Version after Up = %d, err = %v", version, err)
			}
			if err := checker.Check(ctx); err != nil {
				t.Fatalf("Check after Up: %v", err)
			}
			for _, table := range []string{"contract_parents", "contract_children"} {
				assertIntegrationTable(t, ctx, database.GORM(), dialect, table, 1)
			}
			// Exercise native generated IDs and the fixture's foreign key.
			db := database.GORM().WithContext(ctx)
			if err := db.Exec(`INSERT INTO contract_parents (code) VALUES (?)`, "migration-parent").Error; err != nil {
				t.Fatal(err)
			}
			var parentID int64
			if err := db.Raw(`SELECT id FROM contract_parents WHERE code = ?`, "migration-parent").Scan(&parentID).Error; err != nil || parentID <= 0 {
				t.Fatalf("generated parent ID = %d, err = %v", parentID, err)
			}
			if err := db.Exec(`INSERT INTO contract_children (parent_id) VALUES (?)`, parentID).Error; err != nil {
				t.Fatal(err)
			}
			if err := db.Exec(`INSERT INTO contract_children (parent_id) VALUES (?)`, parentID+999).Error; gormdb.Classify(err) != gormdb.ErrorForeignKeyViolation {
				t.Fatalf("fixture foreign key error = %v, want foreign_key_violation", err)
			}
			if err := runner.DownTo(ctx, 0); err != nil {
				t.Fatal(err)
			}
			if version, err := runner.Version(ctx); err != nil || version != 0 {
				t.Fatalf("Version after DownTo(0) = %d, err = %v", version, err)
			}
			for _, table := range []string{"contract_parents", "contract_children"} {
				assertIntegrationTable(t, ctx, db, dialect, table, 0)
			}
			if err := checker.Check(ctx); err == nil {
				t.Fatal("Check accepted rolled-back schema")
			}
		})
	}
}

func integrationDialector(t *testing.T, dialect migrate.Dialect) gorm.Dialector {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	switch dialect {
	case migrate.DialectMySQL:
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
	case migrate.DialectPostgres:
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

func TestResetMigrationIntegrationSchemaDropsOnlyOwnedTables(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+t.TempDir()+"/migration-reset.db"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"goose_db_version", "contract_parents", "contract_children", "unrelated_table"} {
		if err := db.Exec("CREATE TABLE " + table + " (id INTEGER PRIMARY KEY)").Error; err != nil {
			t.Fatal(err)
		}
	}

	for range 2 {
		if err := resetMigrationIntegrationSchema(context.Background(), db); err != nil {
			t.Fatal(err)
		}
	}
	for _, table := range []string{"goose_db_version", "contract_parents", "contract_children"} {
		if db.Migrator().HasTable(table) {
			t.Errorf("migration integration table %s remains after reset", table)
		}
	}
	if !db.Migrator().HasTable("unrelated_table") {
		t.Fatal("reset removed unrelated table")
	}
}

func resetMigrationIntegrationSchema(ctx context.Context, db *gorm.DB) error {
	for _, table := range []string{"contract_children", "contract_parents", "goose_db_version"} {
		if err := db.WithContext(ctx).Migrator().DropTable(table); err != nil {
			return fmt.Errorf("drop migration integration table %s failed", table)
		}
	}
	return nil
}

func assertIntegrationTable(t *testing.T, ctx context.Context, db *gorm.DB, dialect migrate.Dialect, table string, want int64) {
	t.Helper()
	query := `SELECT COUNT(*) FROM information_schema.tables WHERE table_schema = DATABASE() AND table_name = ?`
	if dialect == migrate.DialectPostgres {
		query = `SELECT COUNT(*) FROM information_schema.tables WHERE table_schema = current_schema() AND table_name = ?`
	}
	var count int64
	if err := db.WithContext(ctx).Raw(query, table).Scan(&count).Error; err != nil || count != want {
		t.Fatalf("table %s count = %d, want %d, err = %v", table, count, want, err)
	}
}
