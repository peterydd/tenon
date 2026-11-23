package gintransport_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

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
