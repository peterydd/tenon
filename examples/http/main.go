package main

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/peterydd/tenon/app"
	"github.com/peterydd/tenon/health"
	"github.com/peterydd/tenon/logging"
	tenonotel "github.com/peterydd/tenon/observability/otel"
	tenonprom "github.com/peterydd/tenon/observability/prometheus"
	gintransport "github.com/peterydd/tenon/transport/gin"
)

type readinessShutdown struct {
	registry *health.Registry
}

func (r *readinessShutdown) Name() string                { return "readiness-shutdown" }
func (r *readinessShutdown) Start(context.Context) error { return nil }
func (r *readinessShutdown) Stop(context.Context) error {
	r.registry.BeginShutdown()
	return nil
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	logger, err := logging.New(os.Stdout, logging.Options{Format: logging.FormatJSON})
	if err != nil {
		return err
	}
	telemetry, err := tenonotel.New(context.Background(), tenonotel.Config{
		ServiceName: "tenon-http-example",
		Environment: "local",
		Disabled:    true,
	}, logger)
	if err != nil {
		return err
	}
	metrics, err := tenonprom.NewHTTPMetrics()
	if err != nil {
		return err
	}
	checks := health.NewRegistry()
	if err := checks.Register("self", func(context.Context) error { return nil }); err != nil {
		return err
	}
	corsMiddleware, err := gintransport.CORS(gintransport.CORSConfig{
		AllowOrigins: []string{"http://localhost:3000"},
	})
	if err != nil {
		return err
	}

	gin.SetMode(gin.ReleaseMode)
	router := gin.New()
	if err := router.SetTrustedProxies(nil); err != nil {
		return err
	}
	router.Use(
		gintransport.RequestID(),
		gintransport.Tracing("tenon-http-example", telemetry.TracerProvider(), telemetry.Propagator()),
		gintransport.TraceContext(),
		gintransport.AccessLog(logger),
		gintransport.Metrics(metrics),
		corsMiddleware,
		gintransport.Recovery(logger),
		gintransport.ErrorHandler(),
	)
	if err := gintransport.RegisterHealthRoutes(router, checks); err != nil {
		return err
	}
	router.GET("/metrics", gin.WrapH(metrics.Handler()))
	router.GET("/hello", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"message": "hello from Tenon"})
	})

	address := os.Getenv("TENON_HTTP_ADDR")
	if address == "" {
		address = "127.0.0.1:8080"
	}
	server, err := gintransport.NewServer(router, gintransport.ServerConfig{
		Addr:              address,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
	})
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	application := app.New(telemetry, server, &readinessShutdown{registry: checks})
	return application.Run(ctx)
}
