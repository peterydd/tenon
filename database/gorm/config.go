// Package gormdb manages explicit GORM database configuration and lifecycle.
package gormdb

import (
	"fmt"
	"time"
)

// Config configures a named database and its connection pool. Zero values use
// defaults; SQLite always uses one connection without connection expiry.
type Config struct {
	Name               string
	MaxOpenConns       int
	MaxIdleConns       int
	ConnMaxLifetime    time.Duration
	ConnMaxIdleTime    time.Duration
	PingTimeout        time.Duration
	SlowQueryThreshold time.Duration
}

const (
	defaultMaxOpen            = 25
	defaultMaxIdle            = 10
	defaultConnMaxLifetime    = 30 * time.Minute
	defaultConnMaxIdleTime    = 5 * time.Minute
	defaultPingTimeout        = 5 * time.Second
	defaultSlowQueryThreshold = 200 * time.Millisecond
)

func normalizeConfig(cfg Config, dialect string) (Config, error) {
	if len(cfg.Name) == 0 || len(cfg.Name) > 64 {
		return Config{}, fmt.Errorf("database Name must contain 1 to 64 ASCII bytes")
	}
	for i := 0; i < len(cfg.Name); i++ {
		c := cfg.Name[i]
		if !(c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '.' || c == '_' || c == '-') {
			return Config{}, fmt.Errorf("database Name may contain only ASCII letters, digits, '.', '_' and '-'")
		}
	}
	for _, field := range []struct {
		name  string
		value int64
	}{
		{"MaxOpenConns", int64(cfg.MaxOpenConns)},
		{"MaxIdleConns", int64(cfg.MaxIdleConns)},
		{"ConnMaxLifetime", int64(cfg.ConnMaxLifetime)},
		{"ConnMaxIdleTime", int64(cfg.ConnMaxIdleTime)},
		{"PingTimeout", int64(cfg.PingTimeout)},
		{"SlowQueryThreshold", int64(cfg.SlowQueryThreshold)},
	} {
		if field.value < 0 {
			return Config{}, fmt.Errorf("database %s must not be negative", field.name)
		}
	}

	if dialect == "sqlite" {
		if cfg.MaxOpenConns > 1 {
			return Config{}, fmt.Errorf("database MaxOpenConns must be one for SQLite")
		}
		if cfg.MaxIdleConns > 1 {
			return Config{}, fmt.Errorf("database MaxIdleConns must be one for SQLite")
		}
		cfg.MaxOpenConns, cfg.MaxIdleConns = 1, 1
		cfg.ConnMaxLifetime, cfg.ConnMaxIdleTime = 0, 0
	} else {
		if cfg.MaxOpenConns == 0 {
			cfg.MaxOpenConns = defaultMaxOpen
		}
		if cfg.MaxIdleConns == 0 {
			cfg.MaxIdleConns = defaultMaxIdle
		}
		if cfg.MaxIdleConns > cfg.MaxOpenConns {
			return Config{}, fmt.Errorf("database MaxIdleConns must not exceed MaxOpenConns")
		}
		if cfg.ConnMaxLifetime == 0 {
			cfg.ConnMaxLifetime = defaultConnMaxLifetime
		}
		if cfg.ConnMaxIdleTime == 0 {
			cfg.ConnMaxIdleTime = defaultConnMaxIdleTime
		}
	}
	if cfg.PingTimeout == 0 {
		cfg.PingTimeout = defaultPingTimeout
	}
	if cfg.SlowQueryThreshold == 0 {
		cfg.SlowQueryThreshold = defaultSlowQueryThreshold
	}
	return cfg, nil
}
