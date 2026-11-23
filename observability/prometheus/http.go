// Package prometheus provides application-local Prometheus instruments.
package prometheus

import (
	"fmt"
	"net/http"
	"strconv"
	"time"

	client "github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// HTTPMetrics records bounded-label request counts, durations, and concurrency.
type HTTPMetrics struct {
	registry *client.Registry
	requests *client.CounterVec
	duration *client.HistogramVec
	inFlight client.Gauge
}

// NewHTTPMetrics constructs a private registry with runtime, process, and HTTP collectors.
func NewHTTPMetrics() (*HTTPMetrics, error) {
	registry := client.NewRegistry()
	metrics := &HTTPMetrics{
		registry: registry,
		requests: client.NewCounterVec(client.CounterOpts{
			Namespace: "tenon",
			Subsystem: "http",
			Name:      "requests_total",
			Help:      "Total HTTP requests completed.",
		}, []string{"method", "route", "status"}),
		duration: client.NewHistogramVec(client.HistogramOpts{
			Namespace: "tenon",
			Subsystem: "http",
			Name:      "request_duration_seconds",
			Help:      "HTTP request duration in seconds.",
			Buckets:   client.DefBuckets,
		}, []string{"method", "route", "status"}),
		inFlight: client.NewGauge(client.GaugeOpts{
			Namespace: "tenon",
			Subsystem: "http",
			Name:      "requests_in_flight",
			Help:      "HTTP requests currently being handled.",
		}),
	}
	for _, collector := range []client.Collector{
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
		metrics.requests,
		metrics.duration,
		metrics.inFlight,
	} {
		if err := registry.Register(collector); err != nil {
			return nil, fmt.Errorf("register Prometheus collector: %w", err)
		}
	}
	return metrics, nil
}

// Handler exposes metrics from this instance's private registry.
func (m *HTTPMetrics) Handler() http.Handler {
	return promhttp.HandlerFor(m.registry, promhttp.HandlerOpts{})
}

// Begin increments the number of requests currently being handled.
func (m *HTTPMetrics) Begin() {
	m.inFlight.Inc()
}

// Observe completes one in-flight request and records its result.
func (m *HTTPMetrics) Observe(method, route string, status int, elapsed time.Duration) {
	m.inFlight.Dec()
	labels := []string{method, route, strconv.Itoa(status)}
	m.requests.WithLabelValues(labels...).Inc()
	m.duration.WithLabelValues(labels...).Observe(elapsed.Seconds())
}
