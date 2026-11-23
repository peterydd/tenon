package gormdb

import (
	"fmt"
	"log/slog"
	"time"

	"github.com/peterydd/tenon/logging"
	"gorm.io/gorm"
)

type slowQueryPlugin struct {
	logger    *slog.Logger
	threshold time.Duration
}

func (slowQueryPlugin) Name() string { return "tenon:slowlog" }

func (p slowQueryPlugin) Initialize(db *gorm.DB) error {
	cb := db.Callback()
	type register interface {
		Register(string, func(*gorm.DB)) error
	}
	for _, hook := range []struct {
		name      string
		operation string
		before    register
		after     register
	}{
		{"create", "INSERT", cb.Create().Before("*"), cb.Create().After("*")},
		{"query", "SELECT", cb.Query().Before("*"), cb.Query().After("*")},
		{"update", "UPDATE", cb.Update().Before("*"), cb.Update().After("*")},
		{"delete", "DELETE", cb.Delete().Before("*"), cb.Delete().After("*")},
		{"row", "SELECT", cb.Row().Before("*"), cb.Row().After("*")},
		{"raw", "RAW", cb.Raw().Before("*"), cb.Raw().After("*")},
	} {
		if err := hook.before.Register("tenon:slowlog:before:"+hook.name, p.before); err != nil {
			return fmt.Errorf("register slow query %s before callback: %w", hook.name, err)
		}
		if err := hook.after.Register("tenon:slowlog:after:"+hook.name, p.after(hook.operation)); err != nil {
			return fmt.Errorf("register slow query %s after callback: %w", hook.name, err)
		}
	}
	return nil
}

const slowQueryStartedKey = "tenon:slowlog:started"

func (slowQueryPlugin) before(tx *gorm.DB) {
	tx.InstanceSet(slowQueryStartedKey, time.Now())
}

func (p slowQueryPlugin) after(operation string) func(*gorm.DB) {
	return func(tx *gorm.DB) {
		value, ok := tx.InstanceGet(slowQueryStartedKey)
		if !ok {
			return
		}
		started, ok := value.(time.Time)
		if !ok {
			return
		}
		elapsed := time.Since(started)
		if elapsed < p.threshold {
			return
		}
		ctx := tx.Statement.Context
		logging.FromContext(ctx, p.logger).WarnContext(ctx,
			"database query slow",
			slog.String("operation", operation),
			slog.String("table", tx.Statement.Table),
			slog.Duration("duration", elapsed),
			slog.Int64("rows", tx.RowsAffected),
			slog.String("error_kind", string(Classify(tx.Error))),
		)
	}
}
