package gormdb_test

import (
	"bytes"
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	gormdb "github.com/peterydd/tenon/database/gorm"
	"github.com/peterydd/tenon/logging"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

// Falling back to the global provider or keeping any SQL payload breaks isolation.
func TestTracingUsesExplicitProviderAndRedactsQuery(t *testing.T) {
	exporter, provider := newTraceProvider(t)
	globalExporter, globalProvider := newTraceProvider(t)
	previous := otel.GetTracerProvider()
	otel.SetTracerProvider(globalProvider)
	t.Cleanup(func() { otel.SetTracerProvider(previous) })
	database := newObservedDatabase(t, gormdb.Config{Name: "primary"},
		gormdb.WithTracerProvider(provider), gormdb.WithoutSlowQueryLog())
	if err := database.GORM().Exec(`CREATE TABLE trace_items (value TEXT)`).Error; err != nil {
		t.Fatal(err)
	}
	exporter.Reset()
	var secret string
	if err := database.GORM().WithContext(context.Background()).Raw(
		`/* private-comment */ SELECT ? AS secret`, "private-value",
	).Scan(&secret).Error; err != nil {
		t.Fatal(err)
	}
	if secret != "private-value" {
		t.Fatalf("query result = %q", secret)
	}
	flushTraceProvider(t, provider)
	spans := exporter.GetSpans()
	if len(spans) != 1 {
		t.Fatalf("database spans = %d, want 1", len(spans))
	}
	if got := spanStringAttribute(spans[0], "db.query.text"); got != "SELECT" {
		t.Fatalf("query attribute = %q, want SELECT", got)
	}
	assertSpanRedaction(t, spans, "private-value", "private-comment", "AS secret", "SELECT ?")
	flushTraceProvider(t, globalProvider)
	if spans := globalExporter.GetSpans(); len(spans) != 0 {
		t.Fatalf("global provider received %d database spans", len(spans))
	}
}

// The upstream error event and status description must never receive native text.
func TestTracingRedactsNativeQueryErrors(t *testing.T) {
	exporter, provider := newTraceProvider(t)
	database := newObservedDatabase(t, gormdb.Config{Name: "primary"},
		gormdb.WithTracerProvider(provider), gormdb.WithoutSlowQueryLog())
	err := database.GORM().Raw(`SELECT * FROM "native-error-secret"`).Scan(new(string)).Error
	if err == nil || !strings.Contains(err.Error(), "native-error-secret") {
		t.Fatalf("query error = %v, want native error with sensitive identifier", err)
	}
	flushTraceProvider(t, provider)
	spans := exporter.GetSpans()
	if len(spans) != 1 {
		t.Fatalf("database spans = %d, want 1", len(spans))
	}
	span := spans[0]
	if span.Status.Code != codes.Error || span.Status.Description != "" {
		t.Fatalf("span status = %+v, want Error with empty description", span.Status)
	}
	if got := spanStringAttribute(span, "error.type"); got != "unknown" {
		t.Fatalf("error.type = %q, want unknown", got)
	}
	if len(span.Events) != 0 {
		t.Fatalf("database span recorded error events: %+v", span.Events)
	}
	assertSpanRedaction(t, spans, "native-error-secret", err.Error())
}

func TestTracingDoesNotSanitizeApplicationSpans(t *testing.T) {
	exporter, provider := newTraceProvider(t)
	database := newObservedDatabase(t, gormdb.Config{Name: "primary"},
		gormdb.WithTracerProvider(provider), gormdb.WithoutSlowQueryLog())
	ctx, applicationSpan := provider.Tracer("application").Start(context.Background(), "application")
	applicationSpan.RecordError(errors.New("application-native-message"))
	applicationSpan.SetStatus(codes.Error, "application-status-description")
	if err := database.GORM().WithContext(ctx).Exec(`SELECT 1`).Error; err != nil {
		t.Fatal(err)
	}
	applicationSpan.End()
	flushTraceProvider(t, provider)
	spans := exporter.GetSpans()
	if len(spans) != 2 {
		t.Fatalf("exported spans = %d, want application and database spans", len(spans))
	}
	var application, databaseSpan tracetest.SpanStub
	for _, span := range spans {
		if span.Name == "application" {
			application = span
		} else {
			databaseSpan = span
		}
	}
	if application.Status.Description != "application-status-description" || len(application.Events) != 1 {
		t.Fatalf("application span changed: %+v", application)
	}
	encoded, err := json.Marshal(application.Events)
	if err != nil || !strings.Contains(string(encoded), "application-native-message") {
		t.Fatalf("application error event = %s, marshal error = %v", encoded, err)
	}
	if databaseSpan.Parent.SpanID() != application.SpanContext.SpanID() {
		t.Fatal("database span lost its application parent")
	}
}

func TestTracingIsDisabledWithoutProvider(t *testing.T) {
	exporter, provider := newTraceProvider(t)
	previous := otel.GetTracerProvider()
	otel.SetTracerProvider(provider)
	t.Cleanup(func() { otel.SetTracerProvider(previous) })
	database := newObservedDatabase(t, gormdb.Config{Name: "primary"}, gormdb.WithoutSlowQueryLog())
	if err := database.GORM().Exec(`SELECT 1`).Error; err != nil {
		t.Fatal(err)
	}
	flushTraceProvider(t, provider)
	if spans := exporter.GetSpans(); len(spans) != 0 {
		t.Fatalf("global provider received %d spans without explicit opt-in", len(spans))
	}
}

// Returning a query suffix, comment, or unapproved token would leak payloads.
func TestTracingQueryFormatterAllowsOnlyOperationKeywords(t *testing.T) {
	exporter, provider := newTraceProvider(t)
	database := newObservedDatabase(t, gormdb.Config{Name: "primary"},
		gormdb.WithTracerProvider(provider), gormdb.WithoutSlowQueryLog())
	if _, err := database.SQL().Exec(`CREATE TABLE trace_items (id INTEGER PRIMARY KEY, value TEXT)`); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		query   string
		args    []any
		want    string
		wantErr bool
	}{
		{" \n/* private-comment */ -- private-line\n select ? AS secret", []any{"private-value"}, "SELECT", false},
		{"/* private-one */ /* private-two */INSERT INTO trace_items VALUES (1, ?)", []any{"private-value"}, "INSERT", false},
		{"update trace_items SET value = ? WHERE id = 1", []any{"private-value"}, "UPDATE", false},
		{"delete FROM trace_items WHERE id = 1", nil, "DELETE", false},
		{"CREATE TABLE trace_created (id INTEGER)", nil, "CREATE", false},
		{"ALTER TABLE trace_created ADD COLUMN value TEXT", nil, "ALTER", false},
		{"DROP TABLE trace_created", nil, "DROP", false},
		{"PRAGMA user_version", nil, "PRAGMA", false},
		{"WITH hidden AS (SELECT 1) SELECT * FROM hidden", nil, "OTHER", false},
		{"SELECTOR private-token", nil, "OTHER", true},
		{"/* unterminated-private-comment", nil, "OTHER", false},
	} {
		t.Run(tc.want+" "+tc.query, func(t *testing.T) {
			exporter.Reset()
			err := database.GORM().Exec(tc.query, tc.args...).Error
			if (err != nil) != tc.wantErr {
				t.Fatalf("query error = %v, wantErr %v", err, tc.wantErr)
			}
			flushTraceProvider(t, provider)
			spans := exporter.GetSpans()
			if len(spans) != 1 {
				t.Fatalf("database spans = %d, want 1", len(spans))
			}
			if got := spanStringAttribute(spans[0], "db.query.text"); got != tc.want {
				t.Fatalf("query attribute = %q, want %q", got, tc.want)
			}
			assertSpanRedaction(t, spans, "private-", "trace_items", "trace_created", "hidden")
		})
	}
}

func TestSlowQueryLogsSafeFieldsAndCorrelation(t *testing.T) {
	var output bytes.Buffer
	database := newObservedDatabase(t, gormdb.Config{Name: "primary", SlowQueryThreshold: time.Nanosecond},
		gormdb.WithLogger(slog.New(slog.NewJSONHandler(&output, nil))))
	createSlowLogTable(t, database)
	ctx := logging.WithTraceID(logging.WithRequestID(context.Background(), "request-123"), "trace-456")
	if err := database.GORM().WithContext(ctx).Table("slow_items").Create(map[string]any{
		"id": 1, "value": "private-value",
	}).Error; err != nil {
		t.Fatal(err)
	}
	record := singleSlowLogRecord(t, &output)
	for key, want := range map[string]any{
		"level": "WARN", "msg": "database query slow", "operation": "INSERT", "table": "slow_items",
		"rows": float64(1), "error_kind": "unknown", "request_id": "request-123", "trace_id": "trace-456",
	} {
		if got := record[key]; got != want {
			t.Errorf("%s = %v, want %v", key, got, want)
		}
	}
	if duration, ok := record["duration"].(float64); !ok || duration <= 0 {
		t.Fatalf("duration = %v, want positive nanoseconds", record["duration"])
	}
	if len(record) != 10 {
		t.Fatalf("unexpected slow-log fields: %v", record)
	}
	if strings.Contains(output.String(), "private-value") || strings.Contains(output.String(), "INSERT INTO") {
		t.Fatalf("sensitive data in slow log: %s", output.String())
	}
}

func TestSlowQueryLogsClassifiedErrorsWithoutNativeText(t *testing.T) {
	var output bytes.Buffer
	database := newObservedDatabase(t, gormdb.Config{Name: "primary", SlowQueryThreshold: time.Nanosecond},
		gormdb.WithLogger(slog.New(slog.NewJSONHandler(&output, nil))))
	createSlowLogTable(t, database)
	if _, err := database.SQL().Exec(`INSERT INTO slow_items VALUES (1, 'private-value')`); err != nil {
		t.Fatal(err)
	}
	err := database.GORM().Table("slow_items").Create(map[string]any{"id": 1, "value": "private-value"}).Error
	if err == nil {
		t.Fatal("duplicate insert succeeded")
	}
	record := singleSlowLogRecord(t, &output)
	if got := record["error_kind"]; got != "unique_violation" {
		t.Fatalf("error_kind = %v, want unique_violation", got)
	}
	for _, secret := range []string{"private-value", "INSERT INTO", err.Error(), "UNIQUE constraint"} {
		if strings.Contains(output.String(), secret) {
			t.Fatalf("sensitive error data in slow log: %s", output.String())
		}
	}
}

// A missing callback for any GORM execution path must leave a missing record.
func TestSlowQueryCoversEveryExecutionCallback(t *testing.T) {
	var output bytes.Buffer
	database := newObservedDatabase(t, gormdb.Config{Name: "primary", SlowQueryThreshold: time.Nanosecond},
		gormdb.WithLogger(slog.New(slog.NewJSONHandler(&output, nil))))
	createSlowLogTable(t, database)
	for _, tc := range []struct {
		name      string
		operation string
		execute   func(*gorm.DB) error
	}{
		{"create", "INSERT", func(db *gorm.DB) error { return db.Create(map[string]any{"id": 1, "value": "private-value"}).Error }},
		{"query", "SELECT", func(db *gorm.DB) error { return db.Find(&[]struct{ ID int }{}).Error }},
		{"update", "UPDATE", func(db *gorm.DB) error { return db.Where("id = ?", 1).Update("value", "private-value").Error }},
		{"row", "SELECT", func(db *gorm.DB) error { return db.Select("value").Row().Scan(new(string)) }},
		{"raw", "RAW", func(db *gorm.DB) error {
			return db.Exec(`UPDATE slow_items SET value = ? WHERE id = 1`, "private-value").Error
		}},
		{"delete", "DELETE", func(db *gorm.DB) error { return db.Where("id = ?", 1).Delete(&struct{ ID int }{}).Error }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			output.Reset()
			if err := tc.execute(database.GORM().Table("slow_items")); err != nil {
				t.Fatal(err)
			}
			record := singleSlowLogRecord(t, &output)
			if record["operation"] != tc.operation || record["table"] != "slow_items" {
				t.Fatalf("slow log = %v, want operation %s and table slow_items", record, tc.operation)
			}
			if strings.Contains(output.String(), "private-value") {
				t.Fatalf("query payload leaked: %s", output.String())
			}
		})
	}
}

func TestSlowQueryDisabledOrBelowThresholdEmitsNothing(t *testing.T) {
	for _, tc := range []struct {
		name      string
		threshold time.Duration
		disabled  bool
	}{
		{"explicitly disabled", time.Nanosecond, true},
		{"below threshold", time.Hour, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var output bytes.Buffer
			options := []gormdb.Option{gormdb.WithLogger(slog.New(slog.NewJSONHandler(&output, nil)))}
			if tc.disabled {
				options = append(options, gormdb.WithoutSlowQueryLog())
			}
			database := newObservedDatabase(t, gormdb.Config{Name: "primary", SlowQueryThreshold: tc.threshold}, options...)
			if err := database.GORM().Exec(`SELECT ?`, "private-value").Error; err != nil {
				t.Fatal(err)
			}
			if output.Len() != 0 {
				t.Fatalf("unexpected slow-query log: %s", output.String())
			}
		})
	}
}

func TestSlowQueryDefaultsToSlogLogger(t *testing.T) {
	var output bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&output, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	database := newObservedDatabase(t, gormdb.Config{Name: "primary", SlowQueryThreshold: time.Nanosecond})
	if err := database.GORM().Exec(`SELECT 1`).Error; err != nil {
		t.Fatal(err)
	}
	_ = singleSlowLogRecord(t, &output)
}

func TestTracingAndSlowQueryOptionsRejectNilInputs(t *testing.T) {
	var typedNilProvider *sdktrace.TracerProvider
	for _, option := range []gormdb.Option{
		gormdb.WithLogger(nil), gormdb.WithTracerProvider(nil), gormdb.WithTracerProvider(typedNilProvider),
	} {
		if database, err := gormdb.New(newSQLiteDialector(t), gormdb.Config{Name: "primary"}, option); err == nil {
			_ = database.Stop(context.Background())
			t.Fatal("New accepted a nil observability dependency")
		}
	}
}

// Installation failures must close the real SQL pool and retain both errors.
func TestTracingAndSlowQueryInstallationFailuresClosePool(t *testing.T) {
	_, provider := newTraceProvider(t)
	for _, pluginName := range []string{"otelgorm", "tenon:slowlog"} {
		for _, closeErr := range []error{nil, errors.New("close pool failed")} {
			t.Run(pluginName+" "+stringifyError(closeErr), func(t *testing.T) {
				sqlDB := sql.OpenDB(pluginFailureConnector{&pluginFailureConn{closeErr: closeErr}})
				t.Cleanup(func() { _ = sqlDB.Close() })
				if err := sqlDB.PingContext(context.Background()); err != nil {
					t.Fatal(err)
				}
				dialector := pluginCollisionDialector{
					Dialector:  mysql.New(mysql.Config{Conn: sqlDB, SkipInitializeWithVersion: true}),
					pluginName: pluginName,
				}
				database, err := gormdb.New(dialector, gormdb.Config{Name: "primary"}, gormdb.WithTracerProvider(provider))
				if database != nil || !errors.Is(err, gorm.ErrRegistered) {
					t.Fatalf("New = (%v, %v), want wrapped plugin registration error", database, err)
				}
				if closeErr != nil && !errors.Is(err, closeErr) {
					t.Fatalf("New error = %v, want joined close error", err)
				}
				if err := sqlDB.PingContext(context.Background()); err == nil {
					t.Fatal("pool is still usable after plugin installation failed")
				}
			})
		}
	}
}

func newObservedDatabase(t *testing.T, cfg gormdb.Config, options ...gormdb.Option) *gormdb.Database {
	t.Helper()
	database, err := gormdb.New(newSQLiteDialector(t), cfg, options...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Stop(context.Background()) })
	if err := database.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	return database
}

func newTraceProvider(t *testing.T) (*tracetest.InMemoryExporter, *sdktrace.TracerProvider) {
	t.Helper()
	exporter := tracetest.NewInMemoryExporter()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter))
	t.Cleanup(func() { _ = provider.Shutdown(context.Background()) })
	return exporter, provider
}

func flushTraceProvider(t *testing.T, provider *sdktrace.TracerProvider) {
	t.Helper()
	if err := provider.ForceFlush(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func spanStringAttribute(span tracetest.SpanStub, key string) string {
	for _, attribute := range span.Attributes {
		if string(attribute.Key) == key {
			return attribute.Value.AsString()
		}
	}
	return ""
}

func assertSpanRedaction(t *testing.T, spans tracetest.SpanStubs, secrets ...string) {
	t.Helper()
	encoded, err := json.Marshal(spans)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range secrets {
		if strings.Contains(string(encoded), secret) {
			t.Fatalf("span leaked %q: %s", secret, encoded)
		}
	}
}

func createSlowLogTable(t *testing.T, database *gormdb.Database) {
	t.Helper()
	if _, err := database.SQL().Exec(`CREATE TABLE slow_items (id INTEGER PRIMARY KEY, value TEXT)`); err != nil {
		t.Fatal(err)
	}
}

func singleSlowLogRecord(t *testing.T, output *bytes.Buffer) map[string]any {
	t.Helper()
	lines := strings.Split(strings.TrimSpace(output.String()), "\n")
	if len(lines) != 1 || lines[0] == "" {
		t.Fatalf("slow log = %q, want exactly one record", output.String())
	}
	var record map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &record); err != nil {
		t.Fatal(err)
	}
	return record
}

type pluginCollisionDialector struct {
	gorm.Dialector
	pluginName string
}

func (d pluginCollisionDialector) Initialize(db *gorm.DB) error {
	if err := d.Dialector.Initialize(db); err != nil {
		return err
	}
	db.Plugins[d.pluginName] = collisionPlugin{d.pluginName}
	return nil
}

type collisionPlugin struct{ name string }

func (p collisionPlugin) Name() string            { return p.name }
func (collisionPlugin) Initialize(*gorm.DB) error { return nil }

type pluginFailureConnector struct{ conn driver.Conn }

func (c pluginFailureConnector) Connect(context.Context) (driver.Conn, error) { return c.conn, nil }
func (c pluginFailureConnector) Driver() driver.Driver                        { return pluginFailureDriver{c.conn} }

type pluginFailureDriver struct{ conn driver.Conn }

func (d pluginFailureDriver) Open(string) (driver.Conn, error) { return d.conn, nil }

type pluginFailureConn struct {
	transactionConn
	closeErr error
}

func (c *pluginFailureConn) Close() error { return c.closeErr }

func stringifyError(err error) string {
	if err == nil {
		return "successful close"
	}
	return "failed close"
}
