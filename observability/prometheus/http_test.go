package prometheus_test

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	tenonprom "github.com/peterydd/tenon/observability/prometheus"
)

func TestHTTPMetricsExposeRuntimeAndBoundedRequestLabels(t *testing.T) {
	metrics, err := tenonprom.NewHTTPMetrics()
	if err != nil {
		t.Fatal(err)
	}
	metrics.Begin()
	metrics.Observe("GET", "/users/:id", 200, 10*time.Millisecond)

	recorder := httptest.NewRecorder()
	request := httptest.NewRequest("GET", "/metrics", nil)
	metrics.Handler().ServeHTTP(recorder, request)
	if recorder.Code != 200 {
		t.Fatalf("status = %d", recorder.Code)
	}
	body := recorder.Body.String()
	for _, expected := range []string{
		"go_gc_duration_seconds",
		"process_start_time_seconds",
		`tenon_http_requests_total{method="GET",route="/users/:id",status="200"} 1`,
		"tenon_http_request_duration_seconds",
		"tenon_http_requests_in_flight 0",
	} {
		if !strings.Contains(body, expected) {
			t.Fatalf("metrics missing %q", expected)
		}
	}
}
