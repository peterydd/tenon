package gormdb_test

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"strings"
	"testing"

	gormdb "github.com/peterydd/tenon/database/gorm"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func startSQLiteDatabase(t *testing.T) *gormdb.Database {
	t.Helper()
	database, err := gormdb.New(newSQLiteDialector(t), gormdb.Config{Name: "primary"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Stop(context.Background()) })
	if err := database.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	return database
}

// Omitting Commit or Rollback would leave the wrong rows visible afterward.
func TestWithTransactionCommitsAndRollsBack(t *testing.T) {
	database := startSQLiteDatabase(t)
	if err := database.GORM().Exec(`CREATE TABLE widgets (id INTEGER PRIMARY KEY, name TEXT NOT NULL)`).Error; err != nil {
		t.Fatal(err)
	}
	if err := gormdb.WithTransaction(context.Background(), database.GORM(), nil, func(tx *gorm.DB) error {
		return tx.Exec(`INSERT INTO widgets (id, name) VALUES (1, 'committed')`).Error
	}); err != nil {
		t.Fatal(err)
	}
	sentinel := errors.New("rollback requested")
	err := gormdb.WithTransaction(context.Background(), database.GORM(), nil, func(tx *gorm.DB) error {
		if err := tx.Exec(`INSERT INTO widgets (id, name) VALUES (2, 'rolled-back')`).Error; err != nil {
			return err
		}
		return sentinel
	})
	if !errors.Is(err, sentinel) {
		t.Fatalf("transaction error = %v", err)
	}
	var names []string
	if err := database.GORM().Table("widgets").Order("id").Pluck("name", &names).Error; err != nil {
		t.Fatal(err)
	}
	if len(names) != 1 || names[0] != "committed" {
		t.Fatalf("persisted names = %v, want [committed]", names)
	}
}

func TestWithTransactionRejectsNilInputs(t *testing.T) {
	database := startSQLiteDatabase(t)
	callbackCalled := false
	callback := func(*gorm.DB) error { callbackCalled = true; return nil }
	for _, tc := range []struct {
		name string
		ctx  context.Context
		db   *gorm.DB
		fn   func(*gorm.DB) error
	}{
		{"context", nil, database.GORM(), callback},
		{"database", context.Background(), nil, callback},
		{"callback", context.Background(), database.GORM(), nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := gormdb.WithTransaction(tc.ctx, tc.db, nil, tc.fn); err == nil {
				t.Fatal("accepted nil input")
			}
			if callbackCalled {
				t.Fatal("called callback with invalid inputs")
			}
		})
	}
}

func TestWithTransactionRejectsCanceledContext(t *testing.T) {
	database := startSQLiteDatabase(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := gormdb.WithTransaction(ctx, database.GORM(), nil, func(*gorm.DB) error {
		t.Fatal("called callback after failed begin")
		return nil
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("transaction error = %v, want context.Canceled", err)
	}
}

// A panic must leave no inserted row and must reach the caller unchanged.
func TestWithTransactionRollsBackBeforeRepanicking(t *testing.T) {
	database := startSQLiteDatabase(t)
	if err := database.GORM().Exec(`CREATE TABLE widgets (id INTEGER PRIMARY KEY)`).Error; err != nil {
		t.Fatal(err)
	}
	marker := &struct{ message string }{"callback panic"}
	func() {
		defer func() {
			if recovered := recover(); recovered != marker {
				t.Fatalf("panic = %v, want original marker", recovered)
			}
		}()
		_ = gormdb.WithTransaction(context.Background(), database.GORM(), nil, func(tx *gorm.DB) error {
			if err := tx.Exec(`INSERT INTO widgets VALUES (1)`).Error; err != nil {
				t.Fatal(err)
			}
			panic(marker)
		})
	}()
	var count int64
	if err := database.GORM().Table("widgets").Count(&count).Error; err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("row count after panic = %d, want 0", count)
	}
}

// The driver boundary makes otherwise hard-to-produce rollback failures explicit.
func TestWithTransactionJoinsRollbackError(t *testing.T) {
	callbackErr := errors.New("callback failed")
	rollbackErr := errors.New("rollback failed")
	conn := &transactionConn{tx: &transactionTx{rollbackErr: rollbackErr}}
	db := transactionDatabase(t, conn)
	err := gormdb.WithTransaction(context.Background(), db, nil, func(*gorm.DB) error { return callbackErr })
	if !errors.Is(err, callbackErr) || !errors.Is(err, rollbackErr) {
		t.Fatalf("transaction error = %v, want both callback and rollback errors", err)
	}
	if !conn.tx.rolledBack || conn.tx.committed {
		t.Fatalf("transaction outcome: rollback=%v commit=%v", conn.tx.rolledBack, conn.tx.committed)
	}
}

func TestWithTransactionForwardsReadOnlyOptionsAndContext(t *testing.T) {
	conn := &transactionConn{tx: &transactionTx{}}
	db := transactionDatabase(t, conn)
	type contextKey struct{}
	ctx := context.WithValue(context.Background(), contextKey{}, "request")
	err := gormdb.WithTransaction(ctx, db, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelSerializable}, func(tx *gorm.DB) error {
		if tx.Statement.Context.Value(contextKey{}) != "request" {
			t.Fatal("callback lost request context")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !conn.options.ReadOnly || conn.options.Isolation != driver.IsolationLevel(sql.LevelSerializable) {
		t.Fatalf("driver options = %+v", conn.options)
	}
	if conn.ctx.Value(contextKey{}) != "request" || !conn.tx.committed || conn.tx.rolledBack {
		t.Fatalf("context or transaction outcome lost: commit=%v rollback=%v", conn.tx.committed, conn.tx.rolledBack)
	}
}

func TestWithTransactionPreservesBeginAndCommitErrors(t *testing.T) {
	for _, stage := range []string{"begin", "commit"} {
		t.Run(stage, func(t *testing.T) {
			sentinel := errors.New("driver failure")
			conn := &transactionConn{tx: &transactionTx{}}
			if stage == "begin" {
				conn.beginErr = sentinel
			} else {
				conn.tx.commitErr = sentinel
			}
			called := false
			err := gormdb.WithTransaction(context.Background(), transactionDatabase(t, conn), nil, func(*gorm.DB) error {
				called = true
				return nil
			})
			if !errors.Is(err, sentinel) || !strings.Contains(err.Error(), stage+" transaction") {
				t.Fatalf("transaction error = %v, want wrapped %s error", err, stage)
			}
			if called != (stage == "commit") {
				t.Fatalf("callback called = %v during %s failure", called, stage)
			}
		})
	}
}

func transactionDatabase(t *testing.T, conn *transactionConn) *gorm.DB {
	t.Helper()
	sqlDB := sql.OpenDB(transactionConnector{conn})
	t.Cleanup(func() { _ = sqlDB.Close() })
	db, err := gorm.Open(mysql.New(mysql.Config{Conn: sqlDB, SkipInitializeWithVersion: true}), &gorm.Config{DisableAutomaticPing: true})
	if err != nil {
		t.Fatal(err)
	}
	return db
}

type transactionConnector struct{ conn *transactionConn }

func (c transactionConnector) Connect(context.Context) (driver.Conn, error) { return c.conn, nil }
func (c transactionConnector) Driver() driver.Driver                        { return transactionDriver{c.conn} }

type transactionDriver struct{ conn *transactionConn }

func (d transactionDriver) Open(string) (driver.Conn, error) { return d.conn, nil }

type transactionConn struct {
	tx       *transactionTx
	beginErr error
	options  driver.TxOptions
	ctx      context.Context
}

func (*transactionConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("unexpected prepare")
}
func (*transactionConn) Close() error { return nil }
func (c *transactionConn) Begin() (driver.Tx, error) {
	return c.BeginTx(context.Background(), driver.TxOptions{})
}
func (c *transactionConn) BeginTx(ctx context.Context, options driver.TxOptions) (driver.Tx, error) {
	c.ctx, c.options = ctx, options
	if c.beginErr != nil {
		return nil, c.beginErr
	}
	return c.tx, nil
}

type transactionTx struct {
	rollbackErr error
	commitErr   error
	rolledBack  bool
	committed   bool
}

func (tx *transactionTx) Commit() error   { tx.committed = true; return tx.commitErr }
func (tx *transactionTx) Rollback() error { tx.rolledBack = true; return tx.rollbackErr }
