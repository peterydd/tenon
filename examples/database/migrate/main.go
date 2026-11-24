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

	"github.com/glebarez/sqlite"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"

	gormdb "github.com/peterydd/tenon/database/gorm"
	"github.com/peterydd/tenon/database/migrate"
	"github.com/peterydd/tenon/examples/database/migrations"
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
	if len(args) != 1 {
		return errors.New("usage: migrate up|down|status|version")
	}
	switch args[0] {
	case "up", "down", "status", "version":
	default:
		return errors.New("unsupported migration command; use up, down, status or version")
	}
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
	database, err := gormdb.New(dialector, gormdb.Config{Name: "widgets"})
	if err != nil {
		return errors.New("initialize database failed")
	}
	defer func() {
		if err := database.Stop(context.Background()); err != nil {
			retErr = errors.Join(retErr, errors.New("close database failed"))
		}
	}()
	if err := database.Start(ctx); err != nil {
		return errors.New("start database failed")
	}
	runner, err := migrate.NewRunner(database.SQL(), migrationDialect, migrations.FS, directory)
	if err != nil {
		return err
	}
	switch args[0] {
	case "up":
		return runner.Up(ctx)
	case "down":
		return runner.DownOne(ctx)
	case "status":
		statuses, err := runner.Status(ctx)
		if err != nil {
			return err
		}
		if err := json.NewEncoder(output).Encode(statuses); err != nil {
			return errors.New("write migration status failed")
		}
	case "version":
		version, err := runner.Version(ctx)
		if err != nil {
			return err
		}
		if _, err := fmt.Fprintln(output, version); err != nil {
			return errors.New("write migration version failed")
		}
	}
	return nil
}
