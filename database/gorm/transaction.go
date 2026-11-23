package gormdb

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"gorm.io/gorm"
)

// WithTransaction commits when fn succeeds and rolls back on errors or panics.
// Callback errors are preserved, with rollback failures joined when necessary.
// Panics are re-propagated after attempting rollback. No retries are performed.
func WithTransaction(ctx context.Context, db *gorm.DB, options *sql.TxOptions, fn func(*gorm.DB) error) (result error) {
	if ctx == nil || db == nil || fn == nil {
		return errors.New("transaction context, database, and callback are required")
	}
	tx := db.WithContext(ctx).Begin(options)
	if tx.Error != nil {
		return fmt.Errorf("begin transaction: %w", tx.Error)
	}
	defer func() {
		if recovered := recover(); recovered != nil {
			_ = tx.Rollback().Error
			panic(recovered)
		}
		if result != nil {
			if rollbackErr := tx.Rollback().Error; rollbackErr != nil {
				result = errors.Join(result, fmt.Errorf("rollback transaction: %w", rollbackErr))
			}
		}
	}()
	if err := fn(tx); err != nil {
		return err
	}
	if err := tx.Commit().Error; err != nil {
		return fmt.Errorf("commit transaction: %w", err)
	}
	return nil
}
