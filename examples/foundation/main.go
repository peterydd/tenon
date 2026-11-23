package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/peterydd/tenon/app"
	"github.com/peterydd/tenon/health"
	"github.com/peterydd/tenon/logging"
)

type worker struct {
	logger *slog.Logger
}

func (w *worker) Name() string { return "worker" }

func (w *worker) Start(context.Context) error {
	w.logger.Info("worker started")
	return nil
}

func (w *worker) Stop(context.Context) error {
	w.logger.Info("worker stopped")
	return nil
}

func main() {
	logger, err := logging.New(os.Stdout, logging.Options{Format: logging.FormatJSON})
	if err != nil {
		panic(err)
	}
	checks := health.NewRegistry()
	if err := checks.Register("self", func(context.Context) error { return nil }); err != nil {
		panic(err)
	}
	application := app.New(&worker{logger: logger})
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if err := application.Run(ctx); err != nil {
		logger.Error("application stopped with error", slog.Any("error", err))
		os.Exit(1)
	}
}
