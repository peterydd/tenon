package gintransport_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/peterydd/tenon/health"
	gintransport "github.com/peterydd/tenon/transport/gin"
)

func TestHealthEndpointsReflectReadinessWithoutLeakingErrors(t *testing.T) {
	gin.SetMode(gin.TestMode)
	registry := health.NewRegistry()
	if err := registry.Register("database", func(context.Context) error { return nil }); err != nil {
		t.Fatal(err)
	}
	router := gin.New()
	if err := gintransport.RegisterHealthRoutes(router, registry); err != nil {
		t.Fatal(err)
	}

	assertHealthResponse(t, router, "/livez", http.StatusOK, `"status":"up"`)
	assertHealthResponse(t, router, "/readyz", http.StatusOK, `"database":{"status":"up"}`)

	failing := health.NewRegistry()
	if err := failing.Register("database", func(context.Context) error { return errors.New("password=private") }); err != nil {
		t.Fatal(err)
	}
	failingRouter := gin.New()
	if err := gintransport.RegisterHealthRoutes(failingRouter, failing); err != nil {
		t.Fatal(err)
	}
	recorder := httptest.NewRecorder()
	failingRouter.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if recorder.Code != http.StatusServiceUnavailable || !strings.Contains(recorder.Body.String(), `"database":{"status":"down"}`) {
		t.Fatalf("readiness = %d %s", recorder.Code, recorder.Body.String())
	}
	if strings.Contains(recorder.Body.String(), "private") || strings.Contains(recorder.Body.String(), "password") {
		t.Fatalf("dependency error leaked: %s", recorder.Body.String())
	}
}

func TestHealthEndpointsDuringShutdown(t *testing.T) {
	gin.SetMode(gin.TestMode)
	registry := health.NewRegistry()
	registry.BeginShutdown()
	router := gin.New()
	if err := gintransport.RegisterHealthRoutes(router, registry); err != nil {
		t.Fatal(err)
	}
	assertHealthResponse(t, router, "/livez", http.StatusOK, `"status":"up"`)
	assertHealthResponse(t, router, "/readyz", http.StatusServiceUnavailable, `"status":"down"`)
}

func TestHealthRoutesRejectNilDependencies(t *testing.T) {
	if err := gintransport.RegisterHealthRoutes(nil, health.NewRegistry()); err == nil {
		t.Fatal("RegisterHealthRoutes(nil router) error = nil")
	}
	if err := gintransport.RegisterHealthRoutes(gin.New(), nil); err == nil {
		t.Fatal("RegisterHealthRoutes(nil registry) error = nil")
	}
}

func assertHealthResponse(t *testing.T, router http.Handler, path string, wantStatus int, wantBody string) {
	t.Helper()
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))
	if recorder.Code != wantStatus || !strings.Contains(recorder.Body.String(), wantBody) {
		t.Fatalf("%s = %d %s", path, recorder.Code, recorder.Body.String())
	}
}
