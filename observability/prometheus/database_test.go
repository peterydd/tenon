package prometheus_test

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	gormdb "github.com/peterydd/tenon/database/gorm"
	tenonprom "github.com/peterydd/tenon/observability/prometheus"
)

func TestDBStatsCollectorUsesBoundedLabels(t *testing.T) {
	db := openMetricsDatabase(t)
	collector, err := tenonprom.NewDBStatsCollector("primary", "sqlite", db)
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
	body := scrapeMetrics(t, metrics)
	for _, want := range []string{
		`tenon_database_connections_max{database="primary",dialect="sqlite"} 1`,
		`tenon_database_connections_open{database="primary",dialect="sqlite"} 1`,
		`tenon_database_connections_in_use{database="primary",dialect="sqlite"} 0`,
		`tenon_database_connections_idle{database="primary",dialect="sqlite"} 1`,
		`tenon_database_connection_wait_total{database="primary",dialect="sqlite"} 0`,
		`tenon_database_connection_wait_duration_seconds_total{database="primary",dialect="sqlite"} 0`,
		`tenon_database_connections_closed_max_idle_total{database="primary",dialect="sqlite"} 0`,
		`tenon_database_connections_closed_max_idle_time_total{database="primary",dialect="sqlite"} 0`,
		`tenon_database_connections_closed_max_lifetime_total{database="primary",dialect="sqlite"} 0`,
		"# TYPE tenon_database_connections_max gauge",
		"# TYPE tenon_database_connections_open gauge",
		"# TYPE tenon_database_connections_in_use gauge",
		"# TYPE tenon_database_connections_idle gauge",
		"# TYPE tenon_database_connection_wait_total counter",
		"# TYPE tenon_database_connection_wait_duration_seconds_total counter",
		"# TYPE tenon_database_connections_closed_max_idle_total counter",
		"# TYPE tenon_database_connections_closed_max_idle_time_total counter",
		"# TYPE tenon_database_connections_closed_max_lifetime_total counter",
	} {
		if !strings.Contains(body, want+"\n") {
			t.Errorf("missing %q in scrape:\n%s", want, body)
		}
	}
}

func TestDBStatsCollectorReadsCurrentPoolState(t *testing.T) {
	db := openMetricsDatabase(t)
	collector, err := tenonprom.NewDBStatsCollector("primary", "sqlite", db)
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
	conn, err := db.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	if _, err := db.Conn(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("exhausted pool error = %v, want deadline exceeded", err)
	}
	body := scrapeMetrics(t, metrics)
	for _, want := range []string{
		`tenon_database_connections_in_use{database="primary",dialect="sqlite"} 1`,
		`tenon_database_connections_idle{database="primary",dialect="sqlite"} 0`,
		`tenon_database_connection_wait_total{database="primary",dialect="sqlite"} 1`,
	} {
		if !strings.Contains(body, want+"\n") {
			t.Fatalf("missing %q in scrape:\n%s", want, body)
		}
	}
	const durationPrefix = `tenon_database_connection_wait_duration_seconds_total{database="primary",dialect="sqlite"} `
	var duration float64
	for _, line := range strings.Split(body, "\n") {
		if strings.HasPrefix(line, durationPrefix) {
			duration, err = strconv.ParseFloat(strings.TrimPrefix(line, durationPrefix), 64)
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	if want := db.Stats().WaitDuration.Seconds(); duration <= 0 || duration != want {
		t.Fatalf("wait duration = %g, want %g seconds", duration, want)
	}
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
	db.SetMaxIdleConns(0)
	body = scrapeMetrics(t, metrics)
	for _, want := range []string{
		`tenon_database_connections_open{database="primary",dialect="sqlite"} 0`,
		`tenon_database_connections_in_use{database="primary",dialect="sqlite"} 0`,
		`tenon_database_connections_idle{database="primary",dialect="sqlite"} 0`,
		`tenon_database_connections_closed_max_idle_total{database="primary",dialect="sqlite"} 1`,
	} {
		if !strings.Contains(body, want+"\n") {
			t.Errorf("missing %q after closing idle connections:\n%s", want, body)
		}
	}
}

func TestDBStatsCollectorValidatesLabelsAndPool(t *testing.T) {
	db := openMetricsDatabase(t)
	for _, tc := range []struct {
		name    string
		dialect string
		db      *sql.DB
	}{
		{name: "primary", dialect: "sqlite"},
		{dialect: "sqlite", db: db},
		{name: strings.Repeat("a", 65), dialect: "sqlite", db: db},
		{name: "db host", dialect: "sqlite", db: db},
		{name: "db/tenant", dialect: "sqlite", db: db},
		{name: "db:5432", dialect: "sqlite", db: db},
		{name: "db\n", dialect: "sqlite", db: db},
		{name: "数据库", dialect: "sqlite", db: db},
		{name: "primary", db: db},
		{name: "primary", dialect: "SQLite", db: db},
		{name: "primary", dialect: "mariadb", db: db},
		{name: "primary", dialect: "postgres://host/db", db: db},
	} {
		t.Run(tc.name+"/"+tc.dialect, func(t *testing.T) {
			collector, err := tenonprom.NewDBStatsCollector(tc.name, tc.dialect, tc.db)
			if err == nil || collector != nil {
				t.Fatalf("collector = %v, err = %v; want nil collector and validation error", collector, err)
			}
		})
	}
	for _, tc := range []struct{ name, dialect string }{
		{"Primary_01.eu-west", "mysql"},
		{strings.Repeat("a", 64), "postgres"},
		{"0", "sqlite"},
	} {
		t.Run(tc.name+"/"+tc.dialect, func(t *testing.T) {
			if _, err := tenonprom.NewDBStatsCollector(tc.name, tc.dialect, db); err != nil {
				t.Fatalf("valid labels rejected: %v", err)
			}
		})
	}
}

func openMetricsDatabase(t *testing.T) *sql.DB {
	t.Helper()
	database, err := gormdb.New(sqlite.Open(filepath.Join(t.TempDir(), "metrics.db")), gormdb.Config{Name: "primary"})
	if err != nil {
		t.Fatal(err)
	}
	if err := database.Start(context.Background()); err != nil {
		_ = database.Stop(context.Background())
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := database.Stop(context.Background()); err != nil {
			t.Error(err)
		}
	})
	return database.SQL()
}

func scrapeMetrics(t *testing.T, metrics *tenonprom.HTTPMetrics) string {
	t.Helper()
	recorder := httptest.NewRecorder()
	metrics.Handler().ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("scrape status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	return recorder.Body.String()
}
