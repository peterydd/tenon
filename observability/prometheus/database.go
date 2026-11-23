package prometheus

import (
	"database/sql"
	"errors"

	client "github.com/prometheus/client_golang/prometheus"
)

// DBStatsCollector exports connection pool gauges and cumulative counters with
// only the validated logical database name and fixed dialect as labels.
type DBStatsCollector struct {
	db            *sql.DB
	max           *client.Desc
	open          *client.Desc
	inUse         *client.Desc
	idle          *client.Desc
	waitCount     *client.Desc
	waitDuration  *client.Desc
	maxIdleClosed *client.Desc
	maxIdleTime   *client.Desc
	maxLifetime   *client.Desc
}

var _ client.Collector = (*DBStatsCollector)(nil)

// NewDBStatsCollector constructs a collector for an existing pool. Name must be
// 1 to 64 ASCII letters, digits, '.', '_' or '-'; dialect must be mysql, postgres
// or sqlite. The caller retains ownership of the pool and its lifecycle.
func NewDBStatsCollector(name, dialect string, db *sql.DB) (*DBStatsCollector, error) {
	if db == nil {
		return nil, errors.New("database connection pool must not be nil")
	}
	if len(name) == 0 || len(name) > 64 {
		return nil, errors.New("database name must contain 1 to 64 ASCII bytes")
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		if !(c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '.' || c == '_' || c == '-') {
			return nil, errors.New("database name may contain only ASCII letters, digits, '.', '_' and '-'")
		}
	}
	switch dialect {
	case "mysql", "postgres", "sqlite":
	default:
		return nil, errors.New("database dialect must be mysql, postgres or sqlite")
	}
	labels := client.Labels{"database": name, "dialect": dialect}
	desc := func(name, help string) *client.Desc {
		return client.NewDesc("tenon_database_"+name, help, nil, labels)
	}
	return &DBStatsCollector{
		db:            db,
		max:           desc("connections_max", "Maximum number of open database connections; zero means unlimited."),
		open:          desc("connections_open", "Number of open database connections."),
		inUse:         desc("connections_in_use", "Number of database connections currently in use."),
		idle:          desc("connections_idle", "Number of idle database connections."),
		waitCount:     desc("connection_wait_total", "Total number of waits for a database connection."),
		waitDuration:  desc("connection_wait_duration_seconds_total", "Total time spent waiting for database connections in seconds."),
		maxIdleClosed: desc("connections_closed_max_idle_total", "Total database connections closed due to the maximum idle connection limit."),
		maxIdleTime:   desc("connections_closed_max_idle_time_total", "Total database connections closed due to the maximum idle time."),
		maxLifetime:   desc("connections_closed_max_lifetime_total", "Total database connections closed due to the maximum lifetime."),
	}, nil
}

// Describe sends the descriptors for all database pool metrics.
func (c *DBStatsCollector) Describe(ch chan<- *client.Desc) {
	for _, desc := range []*client.Desc{
		c.max, c.open, c.inUse, c.idle, c.waitCount, c.waitDuration,
		c.maxIdleClosed, c.maxIdleTime, c.maxLifetime,
	} {
		ch <- desc
	}
}

// Collect sends all pool metrics from a single current sql.DBStats snapshot.
func (c *DBStatsCollector) Collect(ch chan<- client.Metric) {
	stats := c.db.Stats()
	ch <- client.MustNewConstMetric(c.max, client.GaugeValue, float64(stats.MaxOpenConnections))
	ch <- client.MustNewConstMetric(c.open, client.GaugeValue, float64(stats.OpenConnections))
	ch <- client.MustNewConstMetric(c.inUse, client.GaugeValue, float64(stats.InUse))
	ch <- client.MustNewConstMetric(c.idle, client.GaugeValue, float64(stats.Idle))
	ch <- client.MustNewConstMetric(c.waitCount, client.CounterValue, float64(stats.WaitCount))
	ch <- client.MustNewConstMetric(c.waitDuration, client.CounterValue, stats.WaitDuration.Seconds())
	ch <- client.MustNewConstMetric(c.maxIdleClosed, client.CounterValue, float64(stats.MaxIdleClosed))
	ch <- client.MustNewConstMetric(c.maxIdleTime, client.CounterValue, float64(stats.MaxIdleTimeClosed))
	ch <- client.MustNewConstMetric(c.maxLifetime, client.CounterValue, float64(stats.MaxLifetimeClosed))
}
