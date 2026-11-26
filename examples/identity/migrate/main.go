package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	gormdb "github.com/peterydd/tenon/database/gorm"
	"github.com/peterydd/tenon/database/migrate"
	"github.com/peterydd/tenon/examples/identity/internal/appconfig"
	"github.com/peterydd/tenon/examples/identity/migrations"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:], os.Getenv, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, getenv func(string) string, output io.Writer) (retErr error) {
	if ctx == nil || output == nil {
		return errors.New("migration command dependencies are invalid")
	}
	if len(args) != 1 {
		return errors.New("usage: migrate up|down|status|version")
	}
	switch args[0] {
	case "up", "down", "status", "version":
	default:
		return errors.New("unsupported migration command; use up, down, status or version")
	}
	cfg, err := appconfig.LoadDatabase(getenv)
	if err != nil {
		return err
	}
	database, err := gormdb.New(cfg.Dialector, gormdb.Config{Name: "identity"})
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
	runner, err := migrate.NewRunner(database.SQL(), cfg.MigrationDialect, migrations.FS, cfg.MigrationDirectory)
	if err != nil {
		return errors.New("initialize migrations failed")
	}
	switch args[0] {
	case "up":
		if err := runner.Up(ctx); err != nil {
			return errors.New("migration up failed")
		}
	case "down":
		if err := runner.DownOne(ctx); err != nil {
			return errors.New("migration down failed")
		}
	case "status":
		statuses, statusErr := runner.Status(ctx)
		if statusErr != nil {
			return errors.New("read migration status failed")
		}
		if err := json.NewEncoder(output).Encode(statuses); err != nil {
			return errors.New("write migration status failed")
		}
	case "version":
		version, versionErr := runner.Version(ctx)
		if versionErr != nil {
			return errors.New("read migration version failed")
		}
		if _, err := fmt.Fprintln(output, version); err != nil {
			return errors.New("write migration version failed")
		}
	}
	return nil
}
