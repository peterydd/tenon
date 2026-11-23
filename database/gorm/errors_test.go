package gormdb_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5/pgconn"
	gormdb "github.com/peterydd/tenon/database/gorm"
	"gorm.io/gorm"
)

// Each literal case catches a missing or overly broad classification branch.
func TestClassify(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want gormdb.ErrorKind
	}{
		{"nil", nil, gormdb.ErrorUnknown},
		{"not found", gorm.ErrRecordNotFound, gormdb.ErrorNotFound},
		{"gorm duplicate", gorm.ErrDuplicatedKey, gormdb.ErrorUniqueViolation},
		{"gorm foreign key", gorm.ErrForeignKeyViolated, gormdb.ErrorForeignKeyViolation},
		{"mysql duplicate", &mysql.MySQLError{Number: 1062}, gormdb.ErrorUniqueViolation},
		{"mysql referenced parent", &mysql.MySQLError{Number: 1451}, gormdb.ErrorForeignKeyViolation},
		{"mysql missing parent", &mysql.MySQLError{Number: 1452}, gormdb.ErrorForeignKeyViolation},
		{"mysql lock timeout", &mysql.MySQLError{Number: 1205}, gormdb.ErrorRetryable},
		{"mysql deadlock", &mysql.MySQLError{Number: 1213}, gormdb.ErrorRetryable},
		{"mysql unknown", &mysql.MySQLError{Number: 1064}, gormdb.ErrorUnknown},
		{"postgres duplicate", &pgconn.PgError{Code: "23505"}, gormdb.ErrorUniqueViolation},
		{"postgres foreign key", &pgconn.PgError{Code: "23503"}, gormdb.ErrorForeignKeyViolation},
		{"postgres serialization", &pgconn.PgError{Code: "40001"}, gormdb.ErrorRetryable},
		{"postgres deadlock", &pgconn.PgError{Code: "40P01"}, gormdb.ErrorRetryable},
		{"postgres unknown", &pgconn.PgError{Code: "42601"}, gormdb.ErrorUnknown},
		{"sqlite busy", sqliteCodeError(5), gormdb.ErrorRetryable},
		{"sqlite locked", sqliteCodeError(6), gormdb.ErrorRetryable},
		{"sqlite busy recovery", sqliteCodeError(261), gormdb.ErrorRetryable},
		{"sqlite locked shared cache", sqliteCodeError(262), gormdb.ErrorRetryable},
		{"sqlite primary key", sqliteCodeError(1555), gormdb.ErrorUniqueViolation},
		{"sqlite unique", sqliteCodeError(2067), gormdb.ErrorUniqueViolation},
		{"sqlite foreign key", sqliteCodeError(787), gormdb.ErrorForeignKeyViolation},
		{"sqlite other constraint", sqliteCodeError(19), gormdb.ErrorUnknown},
		{"wrapped", fmt.Errorf("repository: %w", gorm.ErrRecordNotFound), gormdb.ErrorNotFound},
		{"wrapped gorm duplicate", fmt.Errorf("repository: %w", gorm.ErrDuplicatedKey), gormdb.ErrorUniqueViolation},
		{"wrapped gorm foreign key", fmt.Errorf("repository: %w", gorm.ErrForeignKeyViolated), gormdb.ErrorForeignKeyViolation},
		{"unknown", errors.New("syntax error"), gormdb.ErrorUnknown},
		{"no string matching", errors.New("Error 1062: 23505 UNIQUE constraint failed"), gormdb.ErrorUnknown},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := gormdb.Classify(tc.err); got != tc.want {
				t.Fatalf("Classify() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestClassifyPreservesWrappedNativeErrors(t *testing.T) {
	t.Run("mysql", func(t *testing.T) {
		native := &mysql.MySQLError{Number: 1062, Message: "duplicate"}
		err := fmt.Errorf("repository: %w", native)
		if got := gormdb.Classify(err); got != gormdb.ErrorUniqueViolation {
			t.Fatalf("Classify() = %q", got)
		}
		var extracted *mysql.MySQLError
		if !errors.Is(err, native) || !errors.As(err, &extracted) || extracted != native {
			t.Fatalf("native error lost: %v", err)
		}
	})
	t.Run("postgres", func(t *testing.T) {
		native := &pgconn.PgError{Code: "23503", ConstraintName: "parent_id"}
		err := fmt.Errorf("repository: %w", native)
		if got := gormdb.Classify(err); got != gormdb.ErrorForeignKeyViolation {
			t.Fatalf("Classify() = %q", got)
		}
		var extracted *pgconn.PgError
		if !errors.Is(err, native) || !errors.As(err, &extracted) || extracted != native {
			t.Fatalf("native error lost: %v", err)
		}
	})
	t.Run("sqlite", func(t *testing.T) {
		native := sqliteCodeError(2067)
		err := fmt.Errorf("repository: %w", native)
		if got := gormdb.Classify(err); got != gormdb.ErrorUniqueViolation {
			t.Fatalf("Classify() = %q", got)
		}
		var extracted interface{ Code() int }
		if !errors.Is(err, native) || !errors.As(err, &extracted) || extracted.Code() != 2067 {
			t.Fatalf("native error lost: %v", err)
		}
	})
}

type sqliteCodeError int

func (e sqliteCodeError) Error() string { return "sqlite failure" }
func (e sqliteCodeError) Code() int     { return int(e) }
