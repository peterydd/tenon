package prometheus_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/peterydd/tenon/auth"
	tenonprom "github.com/peterydd/tenon/observability/prometheus"
	client "github.com/prometheus/client_golang/prometheus"
)

var _ auth.Recorder = (*tenonprom.AuthMetrics)(nil)
var _ client.Collector = (*tenonprom.AuthMetrics)(nil)

func TestAuthMetricsExposeAuthenticationAndAuthorizationObservations(t *testing.T) {
	metrics := tenonprom.NewAuthMetrics()
	metrics.ObserveAuth("login", "success")
	metrics.ObserveAuth("refresh", "replay")
	metrics.ObserveAuthorization("denied")

	httpMetrics, err := tenonprom.NewHTTPMetrics()
	if err != nil {
		t.Fatal(err)
	}
	if err := httpMetrics.Register(metrics); err != nil {
		t.Fatal(err)
	}
	body := scrapeMetrics(t, httpMetrics)
	for _, want := range []string{
		`tenon_auth_operations_total{operation="login",outcome="success"} 1`,
		`tenon_auth_operations_total{operation="refresh",outcome="replay"} 1`,
		`tenon_authorization_decisions_total{outcome="denied"} 1`,
	} {
		if !strings.Contains(body, want+"\n") {
			t.Fatalf("metrics missing %q:\n%s", want, body)
		}
	}
}

func TestAuthMetricsMapsUnknownValuesToOther(t *testing.T) {
	metrics := tenonprom.NewAuthMetrics()
	metrics.ObserveAuth("attacker-operation", "attacker-outcome")
	metrics.ObserveAuthorization("attacker-decision")

	httpMetrics, err := tenonprom.NewHTTPMetrics()
	if err != nil {
		t.Fatal(err)
	}
	if err := httpMetrics.Register(metrics); err != nil {
		t.Fatal(err)
	}
	body := scrapeMetrics(t, httpMetrics)
	for _, want := range []string{
		`tenon_auth_operations_total{operation="other",outcome="other"} 1`,
		`tenon_authorization_decisions_total{outcome="other"} 1`,
	} {
		if !strings.Contains(body, want+"\n") {
			t.Fatalf("metrics missing %q:\n%s", want, body)
		}
	}
	for _, forbidden := range []string{"attacker-operation", "attacker-outcome", "attacker-decision"} {
		if strings.Contains(body, forbidden) {
			t.Fatalf("unbounded value %q appeared in scrape:\n%s", forbidden, body)
		}
	}
}

func TestAuthMetricsRegisterDuplicateRetainsAlreadyRegisteredError(t *testing.T) {
	metrics := tenonprom.NewAuthMetrics()
	httpMetrics, err := tenonprom.NewHTTPMetrics()
	if err != nil {
		t.Fatal(err)
	}
	if err := httpMetrics.Register(metrics); err != nil {
		t.Fatal(err)
	}
	err = httpMetrics.Register(metrics)
	var duplicate client.AlreadyRegisteredError
	if !errors.As(err, &duplicate) {
		t.Fatalf("duplicate error = %v, want wrapped AlreadyRegisteredError", err)
	}
	if _, unwrapped := err.(client.AlreadyRegisteredError); unwrapped {
		t.Fatal("duplicate error must include registration context")
	}
}
