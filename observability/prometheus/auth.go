package prometheus

import (
	"github.com/peterydd/tenon/auth"
	client "github.com/prometheus/client_golang/prometheus"
)

// AuthMetrics records authentication operations and authorization decisions
// using bounded operation and outcome labels.
type AuthMetrics struct {
	operations *client.CounterVec
	authorize  *client.CounterVec
}

var _ auth.Recorder = (*AuthMetrics)(nil)
var _ client.Collector = (*AuthMetrics)(nil)

// NewAuthMetrics constructs an authentication metrics collector.
func NewAuthMetrics() *AuthMetrics {
	return &AuthMetrics{
		operations: client.NewCounterVec(client.CounterOpts{
			Namespace: "tenon",
			Subsystem: "auth",
			Name:      "operations_total",
			Help:      "Total authentication operations.",
		}, []string{"operation", "outcome"}),
		authorize: client.NewCounterVec(client.CounterOpts{
			Namespace: "tenon",
			Subsystem: "authorization",
			Name:      "decisions_total",
			Help:      "Total authorization decisions.",
		}, []string{"outcome"}),
	}
}

// ObserveAuth records one authentication operation and its outcome.
func (m *AuthMetrics) ObserveAuth(operation, outcome string) {
	m.operations.WithLabelValues(normalizeAuthOperation(operation), normalizeAuthOutcome(outcome)).Inc()
}

// ObserveAuthorization records one authorization decision.
func (m *AuthMetrics) ObserveAuthorization(outcome string) {
	m.authorize.WithLabelValues(normalizeAuthorizationOutcome(outcome)).Inc()
}

// Describe sends descriptors for all authentication metrics.
func (m *AuthMetrics) Describe(ch chan<- *client.Desc) {
	m.operations.Describe(ch)
	m.authorize.Describe(ch)
}

// Collect sends all authentication metrics.
func (m *AuthMetrics) Collect(ch chan<- client.Metric) {
	m.operations.Collect(ch)
	m.authorize.Collect(ch)
}

func normalizeAuthOperation(value string) string {
	switch value {
	case "authentication", "login", "refresh", "logout", "logout_all", "bootstrap", "user_create", "user_update", "user_disable", "role_replace":
		return value
	default:
		return "other"
	}
}

func normalizeAuthOutcome(value string) string {
	switch value {
	case "success", "missing", "invalid", "invalid_credentials", "rate_limited", "resolver_error", "replay", "revoked", "conflict", "error":
		return value
	default:
		return "other"
	}
}

func normalizeAuthorizationOutcome(value string) string {
	switch value {
	case "allowed", "denied", "missing":
		return value
	default:
		return "other"
	}
}
