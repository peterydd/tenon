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

	"github.com/gin-gonic/gin"
	"github.com/peterydd/tenon/app"
	"github.com/peterydd/tenon/auth/limit"
	"github.com/peterydd/tenon/auth/password"
	"github.com/peterydd/tenon/auth/token"
	gormdb "github.com/peterydd/tenon/database/gorm"
	"github.com/peterydd/tenon/database/migrate"
	"github.com/peterydd/tenon/examples/identity/internal/appconfig"
	identityhttp "github.com/peterydd/tenon/examples/identity/internal/http"
	"github.com/peterydd/tenon/examples/identity/internal/repository"
	"github.com/peterydd/tenon/examples/identity/internal/service"
	"github.com/peterydd/tenon/examples/identity/migrations"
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

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Getenv, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(ctx context.Context, getenv func(string) string, output io.Writer) (retErr error) {
	if ctx == nil || output == nil {
		return errors.New("server command dependencies are invalid")
	}
	cfg, err := appconfig.Load(getenv, appconfig.ModeServer)
	if err != nil {
		return err
	}
	logger, err := logging.New(output, logging.Options{Format: logging.FormatJSON})
	if err != nil {
		return errors.New("initialize logger failed")
	}
	telemetry, err := tenonotel.New(ctx, tenonotel.Config{ServiceName: "tenon-identity", Environment: "local", Disabled: true}, logger)
	if err != nil {
		return errors.New("initialize telemetry failed")
	}
	defer func() {
		if stopErr := telemetry.Stop(context.Background()); stopErr != nil {
			retErr = errors.Join(retErr, errors.New("stop telemetry failed"))
		}
	}()
	database, err := gormdb.New(cfg.Database.Dialector, gormdb.Config{Name: "identity"}, gormdb.WithLogger(logger), gormdb.WithTracerProvider(telemetry.TracerProvider()))
	if err != nil {
		return errors.New("initialize database failed")
	}
	defer func() {
		if stopErr := database.Stop(context.Background()); stopErr != nil {
			retErr = errors.Join(retErr, errors.New("close database failed"))
		}
	}()
	application, _, err := newApplication(database, cfg, telemetry, logger)
	if err != nil {
		return errors.New("configure identity server failed")
	}
	if err := application.Run(ctx); err != nil {
		return errors.New("identity server failed; check connectivity, schema migrations and HTTP address")
	}
	return nil
}

func newApplication(database *gormdb.Database, cfg *appconfig.Config, telemetry *tenonotel.Provider, logger *slog.Logger) (*app.App, http.Handler, error) {
	if database == nil || cfg == nil || telemetry == nil || logger == nil {
		return nil, nil, errors.New("identity application dependencies are required")
	}
	runner, err := migrate.NewRunner(database.SQL(), cfg.Database.MigrationDialect, migrations.FS, cfg.Database.MigrationDirectory)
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
	httpMetrics, err := tenonprom.NewHTTPMetrics()
	if err != nil {
		return nil, nil, err
	}
	authMetrics := tenonprom.NewAuthMetrics()
	collector, err := tenonprom.NewDBStatsCollector("identity", database.Dialect(), database.SQL())
	if err != nil {
		return nil, nil, err
	}
	if err := httpMetrics.Register(authMetrics, collector); err != nil {
		return nil, nil, err
	}
	hasher, err := password.New(password.DefaultConfig())
	if err != nil {
		return nil, nil, err
	}
	tokens, err := token.New(cfg.Token)
	if err != nil {
		return nil, nil, err
	}
	limiter, err := limit.NewMemory(limit.Config{})
	if err != nil {
		return nil, nil, err
	}
	repo, err := repository.New(database.GORM())
	if err != nil {
		return nil, nil, err
	}
	authService, err := service.NewAuthService(repo, hasher, tokens, limiter, authMetrics, service.AuthConfig{FamilyTTL: cfg.FamilyTTL}, service.WithAuthLogger(logger), service.WithAuthTracerProvider(telemetry.TracerProvider()))
	if err != nil {
		return nil, nil, err
	}
	userService, err := service.NewUserService(repo, hasher, authMetrics, service.WithUserLogger(logger), service.WithUserTracerProvider(telemetry.TracerProvider()))
	if err != nil {
		return nil, nil, err
	}
	middleware, err := gintransport.NewAuthMiddleware(tokens, repo, gintransport.WithAuthRecorder(authMetrics))
	if err != nil {
		return nil, nil, err
	}
	handler, err := identityhttp.New(authService, userService, middleware)
	if err != nil {
		return nil, nil, err
	}
	gin.SetMode(gin.ReleaseMode)
	router := gin.New()
	if err := router.SetTrustedProxies(nil); err != nil {
		return nil, nil, err
	}
	router.Use(gintransport.RequestID(), gintransport.Tracing("tenon-identity", telemetry.TracerProvider(), telemetry.Propagator()), gintransport.TraceContext(), gintransport.AccessLog(logger), gintransport.Metrics(httpMetrics), gintransport.Recovery(logger), gintransport.ErrorHandler())
	if err := gintransport.RegisterHealthRoutes(router, checks); err != nil {
		return nil, nil, err
	}
	router.GET("/metrics", gin.WrapH(httpMetrics.Handler()))
	if err := handler.RegisterRoutes(router); err != nil {
		return nil, nil, err
	}
	server, err := gintransport.NewServer(router, gintransport.ServerConfig{Addr: cfg.HTTPAddress, ReadHeaderTimeout: cfg.ReadHeaderTimeout, ReadTimeout: cfg.ReadTimeout, WriteTimeout: cfg.WriteTimeout, IdleTimeout: cfg.IdleTimeout})
	if err != nil {
		return nil, nil, err
	}
	application, err := app.NewWithOptions([]app.Component{telemetry, database, checker, server, &readinessShutdown{registry: checks}}, app.WithShutdownTimeout(cfg.ShutdownTimeout))
	if err != nil {
		return nil, nil, err
	}
	return application, router, nil
}
