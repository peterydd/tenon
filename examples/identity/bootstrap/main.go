package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/peterydd/tenon/auth"
	"github.com/peterydd/tenon/auth/password"
	gormdb "github.com/peterydd/tenon/database/gorm"
	"github.com/peterydd/tenon/database/migrate"
	"github.com/peterydd/tenon/examples/identity/internal/appconfig"
	"github.com/peterydd/tenon/examples/identity/internal/repository"
	"github.com/peterydd/tenon/examples/identity/internal/service"
	"github.com/peterydd/tenon/examples/identity/migrations"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:], os.Getenv); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, getenv func(string) string) (retErr error) {
	if ctx == nil {
		return errors.New("bootstrap command context is invalid")
	}
	if len(args) != 0 {
		return errors.New("usage: bootstrap")
	}
	cfg, err := appconfig.Load(getenv, appconfig.ModeBootstrap)
	if err != nil {
		return err
	}
	database, err := gormdb.New(cfg.Database.Dialector, gormdb.Config{Name: "identity"})
	if err != nil {
		return errors.New("initialize database failed")
	}
	defer func() {
		if stopErr := database.Stop(context.Background()); stopErr != nil {
			retErr = errors.Join(retErr, errors.New("close database failed"))
		}
	}()
	if err := database.Start(ctx); err != nil {
		return errors.New("start database failed")
	}
	runner, err := migrate.NewRunner(database.SQL(), cfg.Database.MigrationDialect, migrations.FS, cfg.Database.MigrationDirectory)
	if err != nil {
		return errors.New("initialize migrations failed")
	}
	checker, err := migrate.NewChecker(runner)
	if err != nil {
		return errors.New("initialize schema checker failed")
	}
	if err := checker.Check(ctx); err != nil {
		return errors.New("schema is not ready; run migrate up")
	}
	repo, err := repository.New(database.GORM())
	if err != nil {
		return errors.New("initialize identity repository failed")
	}
	hasher, err := password.New(password.DefaultConfig())
	if err != nil {
		return errors.New("initialize password hasher failed")
	}
	users, err := service.NewUserService(repo, hasher, auth.NopRecorder{}, service.WithUserLogger(slog.Default()))
	if err != nil {
		return errors.New("initialize user service failed")
	}
	if _, err := users.BootstrapAdmin(ctx, cfg.AdminEmail, cfg.AdminPassword); err != nil {
		// Preserve a stable conflict hint while omitting the email and database cause.
		return errors.New("bootstrap administrator failed; the email may already exist")
	}
	return nil
}
