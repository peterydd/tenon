package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"

	"github.com/peterydd/tenon/app"
	"github.com/peterydd/tenon/apperr"
	gormdb "github.com/peterydd/tenon/database/gorm"
	"github.com/peterydd/tenon/database/migrate"
	"github.com/peterydd/tenon/examples/database/migrations"
	"github.com/peterydd/tenon/health"
	"github.com/peterydd/tenon/logging"
	tenonotel "github.com/peterydd/tenon/observability/otel"
	tenonprom "github.com/peterydd/tenon/observability/prometheus"
	gintransport "github.com/peterydd/tenon/transport/gin"
)

type readinessShutdown struct{ registry *health.Registry }

func (r *readinessShutdown) Name() string                { return "readiness-shutdown" }
func (r *readinessShutdown) Start(context.Context) error { return nil }
func (r *readinessShutdown) Stop(context.Context) error  { r.registry.BeginShutdown(); return nil }

type widget struct {
	ID        int64     `json:"id"`
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"created_at"`
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Getenv, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(ctx context.Context, getenv func(string) string, output io.Writer) (retErr error) {
	dsn := getenv("TENON_DATABASE_DSN")
	if dsn == "" {
		return errors.New("TENON_DATABASE_DSN is required")
	}
	dialect := getenv("TENON_DATABASE_DIALECT")
	if dialect == "" {
		dialect = "mysql"
	}
	var dialector gorm.Dialector
	var migrationDialect migrate.Dialect
	var directory string
	switch dialect {
	case "mysql":
		dialector = mysql.New(mysql.Config{DSN: dsn, SkipInitializeWithVersion: true})
		migrationDialect, directory = migrate.DialectMySQL, "mysql"
	case "postgres":
		dialector = postgres.Open(dsn)
		migrationDialect, directory = migrate.DialectPostgres, "postgres"
	case "sqlite":
		dialector = sqlite.Open(dsn)
		migrationDialect, directory = migrate.DialectSQLite, "sqlite"
	default:
		return errors.New("TENON_DATABASE_DIALECT must be mysql, postgres or sqlite")
	}
	logger, err := logging.New(output, logging.Options{Format: logging.FormatJSON})
	if err != nil {
		return err
	}
	telemetry, err := tenonotel.New(ctx, tenonotel.Config{ServiceName: "tenon-database-example", Environment: "local", Disabled: true}, logger)
	if err != nil {
		return errors.New("initialize telemetry failed")
	}
	defer func() {
		if err := telemetry.Stop(context.Background()); err != nil {
			retErr = errors.Join(retErr, errors.New("stop telemetry failed"))
		}
	}()
	database, err := gormdb.New(dialector, gormdb.Config{Name: "widgets"}, gormdb.WithLogger(logger), gormdb.WithTracerProvider(telemetry.TracerProvider()))
	if err != nil {
		return errors.New("initialize database failed")
	}
	defer func() {
		if err := database.Stop(context.Background()); err != nil {
			retErr = errors.Join(retErr, errors.New("close database failed"))
		}
	}()
	address := getenv("TENON_HTTP_ADDR")
	if address == "" {
		address = "127.0.0.1:8080"
	}
	application, _, err := newApplication(database, migrationDialect, directory, telemetry, logger, address)
	if err != nil {
		return errors.New("configure database server failed")
	}
	// Driver errors can contain credentials. Keep terminal output safe as well as HTTP responses.
	if err := application.Run(ctx); err != nil {
		return errors.New("database server failed; check connectivity, schema migrations and HTTP address")
	}
	return nil
}

func newApplication(database *gormdb.Database, dialect migrate.Dialect, directory string, telemetry *tenonotel.Provider, logger *slog.Logger, address string) (*app.App, http.Handler, error) {
	runner, err := migrate.NewRunner(database.SQL(), dialect, migrations.FS, directory)
	if err != nil {
		return nil, nil, err
	}
	checker, err := migrate.NewChecker(runner)
	if err != nil {
		return nil, nil, err
	}
	checks := health.NewRegistry()
	if err := checks.Register("database", database.HealthCheck); err != nil {
		return nil, nil, err
	}
	if err := checks.Register("database-schema", checker.Check); err != nil {
		return nil, nil, err
	}
	metrics, err := tenonprom.NewHTTPMetrics()
	if err != nil {
		return nil, nil, err
	}
	collector, err := tenonprom.NewDBStatsCollector("widgets", database.Dialect(), database.SQL())
	if err != nil {
		return nil, nil, err
	}
	if err := metrics.Register(collector); err != nil {
		return nil, nil, err
	}
	corsMiddleware, err := gintransport.CORS(gintransport.CORSConfig{AllowOrigins: []string{"http://localhost:3000"}})
	if err != nil {
		return nil, nil, err
	}
	gin.SetMode(gin.ReleaseMode)
	router := gin.New()
	if err := router.SetTrustedProxies(nil); err != nil {
		return nil, nil, err
	}
	router.Use(
		gintransport.RequestID(),
		gintransport.Tracing("tenon-database-example", telemetry.TracerProvider(), telemetry.Propagator()),
		gintransport.TraceContext(),
		gintransport.AccessLog(logger),
		gintransport.Metrics(metrics),
		corsMiddleware,
		gintransport.Recovery(logger),
		gintransport.ErrorHandler(),
	)
	if err := gintransport.RegisterHealthRoutes(router, checks); err != nil {
		return nil, nil, err
	}
	router.GET("/metrics", gin.WrapH(metrics.Handler()))
	router.GET("/widgets/:id", func(c *gin.Context) {
		var result widget
		// Use a bound parameter even for malformed IDs; never interpret a path as SQL.
		queryErr := database.GORM().WithContext(c.Request.Context()).Where("id = ?", c.Param("id")).First(&result).Error
		if errors.Is(queryErr, gorm.ErrRecordNotFound) {
			problem, err := apperr.Wrap(queryErr, "widget_not_found", http.StatusNotFound, "Widget not found", "The requested widget does not exist")
			if err != nil {
				gintransport.Abort(c, err)
				return
			}
			gintransport.Abort(c, problem)
			return
		}
		if queryErr != nil {
			gintransport.Abort(c, queryErr)
			return
		}
		c.JSON(http.StatusOK, result)
	})
	server, err := gintransport.NewServer(router, gintransport.ServerConfig{
		Addr: address, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 15 * time.Second, IdleTimeout: 60 * time.Second,
	})
	if err != nil {
		return nil, nil, err
	}
	application := app.New(telemetry, database, checker, server, &readinessShutdown{registry: checks})
	return application, router, nil
}
