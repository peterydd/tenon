package gintransport_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgconn"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"

	"github.com/peterydd/tenon/apperr"
	"github.com/peterydd/tenon/logging"
	tenonotel "github.com/peterydd/tenon/observability/otel"
	gintransport "github.com/peterydd/tenon/transport/gin"
)

func TestTracingCreatesServerSpanAndCorrelatesAccessLog(t *testing.T) {
	gin.SetMode(gin.TestMode)
	exporter := tracetest.NewInMemoryExporter()
	provider, err := tenonotel.NewWithExporter(tenonotel.Config{ServiceName: "trace-test"}, exporter)
	if err != nil {
		t.Fatal(err)
	}
	defer provider.Stop(context.Background())
	var output bytes.Buffer
	logger, err := logging.New(&output, logging.Options{Format: logging.FormatJSON})
	if err != nil {
		t.Fatal(err)
	}
	router := gin.New()
	router.Use(
		gintransport.Tracing("trace-test", provider.TracerProvider(), provider.Propagator()),
		gintransport.TraceContext(),
		gintransport.AccessLog(logger),
	)
	router.GET("/trace", func(c *gin.Context) { c.Status(http.StatusNoContent) })
	request := httptest.NewRequest(http.MethodGet, "/trace", nil)
	request.Header.Set("traceparent", "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01")
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusNoContent {
		t.Fatalf("status = %d", recorder.Code)
	}
	var entry map[string]any
	if err := json.Unmarshal(output.Bytes(), &entry); err != nil {
		t.Fatal(err)
	}
	if entry["trace_id"] != "4bf92f3577b34da6a3ce929d0e0e4736" {
		t.Fatalf("trace_id = %v", entry["trace_id"])
	}
	spans := exporter.GetSpans()
	if len(spans) != 1 || spans[0].SpanContext.TraceID().String() != "4bf92f3577b34da6a3ce929d0e0e4736" {
		t.Fatalf("exported spans = %#v", spans)
	}
}

// Removing HTTP status redaction would expose native causes attached through
// either c.Error or Abort, even when ErrorHandler produces a safe response.
func TestTracingRedactsGinErrorsWithoutChangingErrorHandling(t *testing.T) {
	const secret = "sensitive-widget-id-sentinel"
	native := &pgconn.PgError{Code: "22P02", Message: `invalid input syntax for type bigint: "` + secret + `"`}
	wrapped, err := apperr.Wrap(native, "widget_query_failed", http.StatusBadRequest, "Invalid widget", "Invalid widget identifier")
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name       string
		errors     []error
		wantType   string
		wantStatus int
	}{
		{"native", []error{native}, "*pgconn.PgError", http.StatusInternalServerError},
		{"wrapped", []error{wrapped}, "*apperr.Error", http.StatusBadRequest},
		{"multiple", []error{native, wrapped}, "_OTHER", http.StatusBadRequest},
	} {
		t.Run(tt.name, func(t *testing.T) {
			gin.SetMode(gin.TestMode)
			exporter := tracetest.NewInMemoryExporter()
			provider, err := tenonotel.NewWithExporter(tenonotel.Config{ServiceName: "trace-test"}, exporter)
			if err != nil {
				t.Fatal(err)
			}
			defer provider.Stop(context.Background())
			router := gin.New()
			// This runs after tracing unwinds, so temporary or permanent error
			// replacement cannot silently break ordinary Gin error consumers.
			router.Use(func(c *gin.Context) {
				c.Next()
				if len(c.Errors) != len(tt.errors) {
					t.Fatalf("attached errors = %d, want %d", len(c.Errors), len(tt.errors))
				}
				for i, original := range tt.errors {
					var cause *pgconn.PgError
					if c.Errors[i].Err != original || !errors.Is(c.Errors[i], native) || !errors.As(c.Errors[i], &cause) || cause != native {
						t.Fatal("tracing changed the original Gin error chain")
					}
				}
			}, gintransport.Tracing("trace-test", provider.TracerProvider(), provider.Propagator()), gintransport.ErrorHandler())
			var parent trace.SpanContext
			router.GET("/widgets/:id", func(c *gin.Context) {
				parent = trace.SpanContextFromContext(c.Request.Context())
				_, child := provider.TracerProvider().Tracer("query-test").Start(c.Request.Context(), "query")
				child.End()
				for _, err := range tt.errors[:len(tt.errors)-1] {
					_ = c.Error(err)
				}
				gintransport.Abort(c, tt.errors[len(tt.errors)-1])
			})
			request := httptest.NewRequest(http.MethodGet, "/widgets/7", nil)
			request.Header.Set("traceparent", "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01")
			recorder := httptest.NewRecorder()
			router.ServeHTTP(recorder, request)
			if recorder.Code != tt.wantStatus || strings.Contains(recorder.Body.String(), secret) {
				t.Fatalf("unsafe or changed response: %d %s", recorder.Code, recorder.Body)
			}
			spans := exporter.GetSpans()
			if len(spans) != 2 {
				t.Fatalf("exported spans = %d, want HTTP parent and query child", len(spans))
			}
			for _, span := range spans {
				// Includes every status description, event, and attribute.
				encoded, err := json.Marshal(span)
				if err != nil {
					t.Fatal(err)
				}
				if strings.Contains(string(encoded), secret) {
					t.Errorf("span %q leaked native error text", span.Name)
				}
				if span.SpanContext.TraceID().String() != "4bf92f3577b34da6a3ce929d0e0e4736" {
					t.Error("tracing lost propagated trace ID")
				}
				if span.SpanKind != trace.SpanKindServer {
					if span.Parent.SpanID() != parent.SpanID() {
						t.Error("query span lost HTTP parent")
					}
					continue
				}
				if span.Status.Code != codes.Error {
					t.Errorf("HTTP span status = %v, want Error", span.Status.Code)
				}
				var errorType string
				for _, attr := range span.Attributes {
					if attr.Key == "error.type" {
						errorType = attr.Value.AsString()
					}
				}
				if errorType != tt.wantType {
					t.Errorf("error.type = %q, want %q", errorType, tt.wantType)
				}
			}
		})
	}
}
