package gormdb_test

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/peterydd/tenon/app"
	gormdb "github.com/peterydd/tenon/database/gorm"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func newSQLiteDialector(t *testing.T) gorm.Dialector {
	t.Helper()
	return sqlite.Open(filepath.Join(t.TempDir(), "tenon.db"))
}

func TestDatabaseLifecycleAppliesSQLiteDefaults(t *testing.T) {
	database, err := gormdb.New(newSQLiteDialector(t), gormdb.Config{Name: "primary"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Stop(context.Background()) })
	var _ app.Component = database
	if database.Name() != "database:primary" || database.Dialect() != "sqlite" {
		t.Fatalf("name=%q dialect=%q", database.Name(), database.Dialect())
	}
	if err := database.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if stats := database.SQL().Stats(); stats.MaxOpenConnections != 1 {
		t.Fatalf("MaxOpenConnections = %d", stats.MaxOpenConnections)
	}
	if err := database.GORM().Exec("CREATE TABLE lifecycle (id INTEGER PRIMARY KEY)").Error; err != nil {
		t.Fatal(err)
	}
	if _, err := database.SQL().ExecContext(context.Background(), "INSERT INTO lifecycle (id) VALUES (1)"); err != nil {
		t.Fatal(err)
	}
	if err := database.HealthCheck(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := database.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := database.Stop(context.Background()); err != nil {
		t.Fatalf("second Stop() = %v", err)
	}
	if err := database.SQL().PingContext(context.Background()); err == nil {
		t.Fatal("PingContext() succeeded after Stop")
	}
}

// Losing any validation branch would allow the corresponding invalid value.
func TestConfigRejectsInvalidValues(t *testing.T) {
	tests := []struct {
		name  string
		cfg   gormdb.Config
		field string
	}{
		{"empty name", gormdb.Config{}, "Name"},
		{"space in name", gormdb.Config{Name: "two words"}, "Name"},
		{"DSN in name", gormdb.Config{Name: "secret@tcp(host)/db"}, "Name"},
		{"unicode name", gormdb.Config{Name: "primáry"}, "Name"},
		{"65 byte name", gormdb.Config{Name: strings.Repeat("a", 65)}, "Name"},
		{"negative open", gormdb.Config{Name: "primary", MaxOpenConns: -1}, "MaxOpenConns"},
		{"negative idle", gormdb.Config{Name: "primary", MaxIdleConns: -1}, "MaxIdleConns"},
		{"negative lifetime", gormdb.Config{Name: "primary", ConnMaxLifetime: -1}, "ConnMaxLifetime"},
		{"negative idle time", gormdb.Config{Name: "primary", ConnMaxIdleTime: -1}, "ConnMaxIdleTime"},
		{"negative ping timeout", gormdb.Config{Name: "primary", PingTimeout: -1}, "PingTimeout"},
		{"negative slow threshold", gormdb.Config{Name: "primary", SlowQueryThreshold: -1}, "SlowQueryThreshold"},
		{"idle exceeds open", gormdb.Config{Name: "primary", MaxOpenConns: 2, MaxIdleConns: 3}, "MaxIdleConns"},
		{"default idle exceeds open", gormdb.Config{Name: "primary", MaxOpenConns: 2}, "MaxIdleConns"},
		{"idle exceeds default open", gormdb.Config{Name: "primary", MaxIdleConns: 26}, "MaxIdleConns"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := gormdb.New(newMySQLDialector(), tt.cfg)
			if err == nil || !strings.Contains(err.Error(), tt.field) {
				t.Fatalf("New() error = %v, want invalid %s", err, tt.field)
			}
			if strings.Contains(err.Error(), "secret") {
				t.Fatalf("New() leaked sensitive name: %v", err)
			}
		})
	}
}

func TestConfigAcceptsValidNameBoundaries(t *testing.T) {
	for _, name := range []string{"Aaz09._-", strings.Repeat("a", 64)} {
		t.Run(name, func(t *testing.T) {
			database, err := gormdb.New(newMySQLDialector(), gormdb.Config{Name: name})
			if err != nil {
				t.Fatal(err)
			}
			defer database.Stop(context.Background())
			if database.Name() != "database:"+name {
				t.Fatalf("Name() = %q", database.Name())
			}
		})
	}
}

func TestConfigSQLiteRejectsMultipleConnections(t *testing.T) {
	for _, cfg := range []gormdb.Config{
		{Name: "primary", MaxOpenConns: 2},
		{Name: "primary", MaxIdleConns: 2},
	} {
		if _, err := gormdb.New(newSQLiteDialector(t), cfg); err == nil {
			t.Fatalf("New(%+v) accepted multiple SQLite connections", cfg)
		}
	}
}

func TestConfigSQLiteDisablesConnectionExpiry(t *testing.T) {
	database, err := gormdb.New(newSQLiteDialector(t), gormdb.Config{
		Name: "primary", MaxOpenConns: 1, MaxIdleConns: 1,
		ConnMaxLifetime: time.Nanosecond, ConnMaxIdleTime: time.Nanosecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer database.Stop(context.Background())
	for range 3 {
		if err := database.HealthCheck(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	stats := database.SQL().Stats()
	if stats.Idle != 1 || stats.MaxLifetimeClosed != 0 || stats.MaxIdleTimeClosed != 0 {
		t.Fatalf("SQLite pool expires or discards its only connection: %+v", stats)
	}
}

type unsupportedDialector struct{ gorm.Dialector }

func (unsupportedDialector) Name() string { return "unsupported" }

func TestDatabaseRejectsInvalidDialectors(t *testing.T) {
	var typedNil *mysql.Dialector
	for _, dialector := range []gorm.Dialector{nil, typedNil, unsupportedDialector{}} {
		if _, err := gormdb.New(dialector, gormdb.Config{Name: "primary"}); err == nil {
			t.Fatal("New() accepted an invalid dialector")
		}
	}
}

func TestDatabaseRejectsNilOption(t *testing.T) {
	if _, err := gormdb.New(newSQLiteDialector(t), gormdb.Config{Name: "primary"}, nil); err == nil {
		t.Fatal("New() accepted a nil Option")
	}
}

func TestDatabaseHealthCheckRespectsCallerContext(t *testing.T) {
	database, err := gormdb.New(newSQLiteDialector(t), gormdb.Config{Name: "primary"})
	if err != nil {
		t.Fatal(err)
	}
	defer database.Stop(context.Background())
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for name, check := range map[string]func(context.Context) error{
		"Start": database.Start, "HealthCheck": database.HealthCheck,
	} {
		t.Run(name, func(t *testing.T) {
			if err := check(ctx); !errors.Is(err, context.Canceled) {
				t.Fatalf("canceled context: error = %v", err)
			}
			if err := check(nil); err == nil {
				t.Fatal("nil context accepted")
			}
		})
	}
}

func TestDatabaseHealthCheckBoundsConnectionWait(t *testing.T) {
	database, err := gormdb.New(newSQLiteDialector(t), gormdb.Config{Name: "primary", PingTimeout: 20 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	defer database.Stop(context.Background())
	conn, err := database.SQL().Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := database.HealthCheck(context.Background()); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("exhausted pool: error = %v, want deadline exceeded", err)
	}
}

func TestDatabaseStopIsSafeConcurrently(t *testing.T) {
	database, err := gormdb.New(newSQLiteDialector(t), gormdb.Config{Name: "primary"})
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() {
			if err := database.Stop(context.Background()); err != nil {
				t.Errorf("Stop() = %v", err)
			}
		})
	}
	wg.Wait()
	if err := database.HealthCheck(context.Background()); err == nil {
		t.Fatal("HealthCheck() succeeded after concurrent Stop")
	}
}

func TestDatabasePreservesNativeConstraintErrors(t *testing.T) {
	database, err := gormdb.New(newSQLiteDialector(t), gormdb.Config{Name: "primary"})
	if err != nil {
		t.Fatal(err)
	}
	defer database.Stop(context.Background())
	for _, query := range []string{"CREATE TABLE items (id INTEGER PRIMARY KEY)", "INSERT INTO items VALUES (1)"} {
		if err := database.GORM().Exec(query).Error; err != nil {
			t.Fatal(err)
		}
	}
	err = database.GORM().Exec("INSERT INTO items VALUES (1)").Error
	var native interface{ Code() int }
	if !errors.As(err, &native) || native.Code() != 1555 {
		t.Fatalf("duplicate primary key error = %v, want native SQLite code 1555", err)
	}
}

func newMySQLDialector() gorm.Dialector {
	return mysql.New(mysql.Config{
		DSN: "tenon:secret@tcp(127.0.0.1:1)/tenon?timeout=1s", SkipInitializeWithVersion: true,
	})
}

func TestMySQLConstructionDoesNotConnect(t *testing.T) {
	started := time.Now()
	database, err := gormdb.New(newMySQLDialector(), gormdb.Config{Name: "primary", PingTimeout: 20 * time.Millisecond})
	if err != nil {
		t.Fatalf("New() must defer connection until Start: %v", err)
	}
	defer database.Stop(context.Background())
	if elapsed := time.Since(started); elapsed > time.Second {
		t.Fatalf("New() took %v", elapsed)
	}
	if stats := database.SQL().Stats(); stats.OpenConnections != 0 || stats.MaxOpenConnections != 25 {
		t.Fatalf("MySQL construction pool stats = %+v", stats)
	}
	if err := database.Start(context.Background()); err == nil {
		t.Fatal("Start() succeeded against an unreachable server")
	}
}

func TestConfigAppliesExplicitMySQLPoolLimit(t *testing.T) {
	database, err := gormdb.New(newMySQLDialector(), gormdb.Config{Name: "primary", MaxOpenConns: 8, MaxIdleConns: 4})
	if err != nil {
		t.Fatal(err)
	}
	defer database.Stop(context.Background())
	if stats := database.SQL().Stats(); stats.MaxOpenConnections != 8 {
		t.Fatalf("MaxOpenConnections = %d, want 8", stats.MaxOpenConnections)
	}
}
