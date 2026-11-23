package gormdb

import (
	"errors"

	"github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/gorm"
)

// ErrorKind identifies a stable category without replacing the native error.
type ErrorKind string

const (
	// ErrorUnknown indicates a nil error or an error with no recognized category.
	ErrorUnknown ErrorKind = "unknown"
	// ErrorNotFound indicates that a requested record was not found.
	ErrorNotFound ErrorKind = "not_found"
	// ErrorUniqueViolation indicates a duplicate primary key or unique value.
	ErrorUniqueViolation ErrorKind = "unique_violation"
	// ErrorForeignKeyViolation indicates a failed foreign key constraint.
	ErrorForeignKeyViolation ErrorKind = "foreign_key_violation"
	// ErrorRetryable categorizes lock contention, deadlocks, or serialization
	// failures; this category does not trigger retries.
	ErrorRetryable ErrorKind = "retryable"
)

// Classify inspects GORM sentinels and native driver codes, including wrapped
// errors. Retryable identifies a failure category; callers decide retry policy.
func Classify(err error) ErrorKind {
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		return ErrorNotFound
	case errors.Is(err, gorm.ErrDuplicatedKey):
		return ErrorUniqueViolation
	case errors.Is(err, gorm.ErrForeignKeyViolated):
		return ErrorForeignKeyViolation
	}
	var mysqlErr *mysql.MySQLError
	if errors.As(err, &mysqlErr) {
		switch mysqlErr.Number {
		case 1062:
			return ErrorUniqueViolation
		case 1451, 1452:
			return ErrorForeignKeyViolation
		case 1205, 1213:
			return ErrorRetryable
		}
	}
	var postgresErr *pgconn.PgError
	if errors.As(err, &postgresErr) {
		switch postgresErr.Code {
		case "23505":
			return ErrorUniqueViolation
		case "23503":
			return ErrorForeignKeyViolation
		case "40001", "40P01":
			return ErrorRetryable
		}
	}
	var sqliteErr interface{ Code() int }
	if errors.As(err, &sqliteErr) {
		code := sqliteErr.Code()
		switch code {
		case 1555, 2067:
			return ErrorUniqueViolation
		case 787:
			return ErrorForeignKeyViolation
		}
		if base := code & 0xff; base == 5 || base == 6 {
			return ErrorRetryable
		}
	}
	return ErrorUnknown
}
