package gintransport_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	tenonprom "github.com/peterydd/tenon/observability/prometheus"
	gintransport "github.com/peterydd/tenon/transport/gin"
)

func TestMetricsAggregateConcretePathsByRouteTemplate(t *testing.T) {
	gin.SetMode(gin.TestMode)
	metrics, err := tenonprom.NewHTTPMetrics()
	if err != nil {
		t.Fatal(err)
	}
	router := gin.New()
	router.Use(gintransport.Metrics(metrics))
	router.GET("/users/:id", func(c *gin.Context) { c.Status(http.StatusOK) })
	for _, path := range []string{"/users/42", "/users/99", "/missing/12345"} {
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))
	}
	recorder := httptest.NewRecorder()
	customMethodRequest := httptest.NewRequest("BREW-tenant-123", "/users/7", nil)
	router.ServeHTTP(recorder, customMethodRequest)

	recorder = httptest.NewRecorder()
	metrics.Handler().ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	body := recorder.Body.String()
	if !strings.Contains(body, `tenon_http_requests_total{method="GET",route="/users/:id",status="200"} 2`) {
		t.Fatalf("route template metric missing:\n%s", body)
	}
	if !strings.Contains(body, `tenon_http_requests_total{method="GET",route="unmatched",status="404"} 1`) {
		t.Fatalf("unmatched metric missing:\n%s", body)
	}
	if !strings.Contains(body, `tenon_http_requests_total{method="OTHER",route="unmatched",status="404"} 1`) {
		t.Fatalf("normalized custom method metric missing:\n%s", body)
	}
	if strings.Contains(body, "BREW-tenant-123") {
		t.Fatal("custom HTTP method leaked into metric labels")
	}
	for _, concrete := range []string{"/users/42", "/users/99", "/missing/12345"} {
		if strings.Contains(body, concrete) {
			t.Fatalf("concrete path leaked into labels: %s", concrete)
		}
	}
}
