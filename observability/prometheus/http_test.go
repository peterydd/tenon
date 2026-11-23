package prometheus_test

import (
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	tenonprom "github.com/peterydd/tenon/observability/prometheus"
	client "github.com/prometheus/client_golang/prometheus"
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

func TestHTTPMetricsRegisterWrapsDuplicateError(t *testing.T) {
	metrics, err := tenonprom.NewHTTPMetrics()
	if err != nil {
		t.Fatal(err)
	}
	collector, err := tenonprom.NewDBStatsCollector("primary", "sqlite", openMetricsDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	if err := metrics.Register(collector); err != nil {
		t.Fatal(err)
	}
	err = metrics.Register(collector)
	var duplicate client.AlreadyRegisteredError
	if !errors.As(err, &duplicate) {
		t.Fatalf("duplicate error = %v, want wrapped AlreadyRegisteredError", err)
	}
	if _, unwrapped := err.(client.AlreadyRegisteredError); unwrapped {
		t.Fatal("duplicate error must include registration context")
	}
}

func TestHTTPMetricsRegisterRejectsUninitializedRegistry(t *testing.T) {
	for _, metrics := range []*tenonprom.HTTPMetrics{nil, {}} {
		if err := metrics.Register(); err == nil {
			t.Fatal("uninitialized registry accepted registration")
		}
	}
}

func TestHTTPMetricsRegisterKeepsEarlierCollectorsOnFailure(t *testing.T) {
	for _, failure := range []string{"nil", "duplicate"} {
		t.Run(failure, func(t *testing.T) {
			metrics, err := tenonprom.NewHTTPMetrics()
			if err != nil {
				t.Fatal(err)
			}
			first := client.NewGauge(client.GaugeOpts{Name: "first_registered", Help: "First collector."})
			first.Set(7)
			last := client.NewGauge(client.GaugeOpts{Name: "last_unregistered", Help: "Last collector."})
			var failing client.Collector
			if failure == "duplicate" {
				failing = first
			}
			if err := metrics.Register(first, failing, last); err == nil {
				t.Fatal("invalid collector accepted")
			}
			body := scrapeMetrics(t, metrics)
			if !strings.Contains(body, "first_registered 7\n") {
				t.Fatalf("first collector lost after registration failure:\n%s", body)
			}
			if strings.Contains(body, "last_unregistered") {
				t.Fatal("collector after failure was registered")
			}
		})
	}
}

func TestHTTPMetricsRegisterUsesExistingPrivateRegistry(t *testing.T) {
	first, err := tenonprom.NewHTTPMetrics()
	if err != nil {
		t.Fatal(err)
	}
	second, err := tenonprom.NewHTTPMetrics()
	if err != nil {
		t.Fatal(err)
	}
	first.Begin()
	first.Observe("GET", "/registered", 200, time.Millisecond)
	collector := client.NewGauge(client.GaugeOpts{Name: "private_registered", Help: "Application collector."})
	collector.Set(9)
	if err := first.Register(collector); err != nil {
		t.Fatal(err)
	}
	body := scrapeMetrics(t, first)
	for _, want := range []string{
		"private_registered 9\n",
		`tenon_http_requests_total{method="GET",route="/registered",status="200"} 1`,
		"go_gc_duration_seconds",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("existing private registry missing %q", want)
		}
	}
	if strings.Contains(scrapeMetrics(t, second), "private_registered") {
		t.Fatal("registration leaked into another instance")
	}
	if err := first.Register(); err != nil {
		t.Fatalf("empty registration: %v", err)
	}
}
