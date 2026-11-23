package gormdb

import (
	"context"
	"database/sql"
	"fmt"
	"reflect"
	"sync"
	"time"

	"github.com/peterydd/tenon/app"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

// Database owns a GORM handle and its underlying SQL connection pool.
type Database struct {
	name        string
	dialect     string
	gormDB      *gorm.DB
	sqlDB       *sql.DB
	pingTimeout time.Duration
	stopOnce    sync.Once
	stopErr     error
}

var _ app.Component = (*Database)(nil)

// New validates configuration and initializes the dialector without an automatic
// Ping. MySQL callers must set SkipInitializeWithVersion to defer network I/O
// until Start; custom dialectors must also avoid network I/O in Initialize.
func New(dialector gorm.Dialector, cfg Config, optionFns ...Option) (*Database, error) {
	if dialector == nil || (reflect.ValueOf(dialector).Kind() == reflect.Pointer && reflect.ValueOf(dialector).IsNil()) {
		return nil, fmt.Errorf("database Dialector is required")
	}
	dialect := dialector.Name()
	switch dialect {
	case "mysql", "postgres", "sqlite":
	default:
		return nil, fmt.Errorf("database Dialector must be mysql, postgres or sqlite")
	}
	cfg, err := normalizeConfig(cfg, dialect)
	if err != nil {
		return nil, err
	}
	resolvedOptions := options{}
	for i, optionFn := range optionFns {
		if optionFn == nil {
			return nil, fmt.Errorf("database Option %d must not be nil", i)
		}
		if err := optionFn(&resolvedOptions); err != nil {
			return nil, fmt.Errorf("database Option %d: %w", i, err)
		}
	}
	gormDB, err := gorm.Open(dialector, &gorm.Config{
		DisableAutomaticPing: true,
		TranslateError:       false,
		Logger:               gormlogger.Discard,
	})
	if err != nil {
		return nil, fmt.Errorf("initialize database: %w", err)
	}
	sqlDB, err := gormDB.DB()
	if err != nil {
		return nil, fmt.Errorf("get database connection pool: %w", err)
	}
	sqlDB.SetMaxOpenConns(cfg.MaxOpenConns)
	sqlDB.SetMaxIdleConns(cfg.MaxIdleConns)
	sqlDB.SetConnMaxLifetime(cfg.ConnMaxLifetime)
	sqlDB.SetConnMaxIdleTime(cfg.ConnMaxIdleTime)
	return &Database{
		name: "database:" + cfg.Name, dialect: dialect,
		gormDB: gormDB, sqlDB: sqlDB, pingTimeout: cfg.PingTimeout,
	}, nil
}

// Name returns the database's application component name.
func (d *Database) Name() string { return d.name }

// Start verifies connectivity using the caller's context and configured timeout.
func (d *Database) Start(ctx context.Context) error { return d.HealthCheck(ctx) }

// Stop closes the underlying pool once, returning the same result on later calls.
func (d *Database) Stop(context.Context) error {
	d.stopOnce.Do(func() { d.stopErr = d.sqlDB.Close() })
	return d.stopErr
}

// GORM returns the handle callers use with explicit request contexts.
func (d *Database) GORM() *gorm.DB { return d.gormDB }

// SQL returns the underlying connection pool.
func (d *Database) SQL() *sql.DB { return d.sqlDB }

// HealthCheck pings the pool, bounded by both the caller and configured timeout.
func (d *Database) HealthCheck(ctx context.Context) error {
	if ctx == nil {
		return fmt.Errorf("database health check context is required")
	}
	ctx, cancel := context.WithTimeout(ctx, d.pingTimeout)
	defer cancel()
	if err := d.sqlDB.PingContext(ctx); err != nil {
		return fmt.Errorf("ping %s: %w", d.name, err)
	}
	return nil
}

// Dialect returns the validated GORM dialector name.
func (d *Database) Dialect() string { return d.dialect }
