package gintransport_test

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/peterydd/tenon/logging"
	gintransport "github.com/peterydd/tenon/transport/gin"
)

func testLogger(t *testing.T, output *bytes.Buffer) *slog.Logger {
	t.Helper()
	logger, err := logging.New(output, logging.Options{Format: logging.FormatJSON})
	if err != nil {
		t.Fatal(err)
	}
	return logger
}

func TestRequestIDPreservesIncomingAndGeneratesMissing(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(gintransport.RequestID())
	router.GET("/id", func(c *gin.Context) { c.Status(http.StatusNoContent) })

	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/id", nil)
	request.Header.Set("X-Request-ID", "incoming-id")
	router.ServeHTTP(recorder, request)
	if got := recorder.Header().Get("X-Request-ID"); got != "incoming-id" {
		t.Fatalf("request ID = %q", got)
	}

	recorder = httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/id", nil))
	generated := recorder.Header().Get("X-Request-ID")
	if !regexp.MustCompile(`^[0-9a-f]{32}$`).MatchString(generated) {
		t.Fatalf("generated request ID = %q", generated)
	}
}

func TestRequestIDRejectsUntrustedValues(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(gintransport.RequestID())
	router.GET("/id", func(c *gin.Context) { c.Status(http.StatusNoContent) })

	for name, incoming := range map[string]string{
		"invalid character": "tenant/request",
		"embedded space":    "tenant request",
		"too long":          strings.Repeat("a", 129),
	} {
		t.Run(name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodGet, "/id", nil)
			request.Header.Set("X-Request-ID", incoming)
			router.ServeHTTP(recorder, request)

			generated := recorder.Header().Get("X-Request-ID")
			if generated == incoming || !regexp.MustCompile(`^[0-9a-f]{32}$`).MatchString(generated) {
				t.Fatalf("request ID = %q for incoming %q", generated, incoming)
			}
		})
	}
}

func TestRecoveryReturnsSafeProblemAndLogsStack(t *testing.T) {
	gin.SetMode(gin.TestMode)
	var output bytes.Buffer
	router := gin.New()
	router.Use(gintransport.RequestID(), gintransport.Recovery(testLogger(t, &output)))
	router.GET("/panic", func(*gin.Context) { panic("private panic") })

	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/panic", nil))
	if recorder.Code != http.StatusInternalServerError || strings.Contains(recorder.Body.String(), "private panic") {
		t.Fatalf("response = %d %s", recorder.Code, recorder.Body.String())
	}
	if !strings.Contains(output.String(), "panic recovered") || !strings.Contains(output.String(), "stack") {
		t.Fatalf("log = %s", output.String())
	}
}

func TestRecoveryDoesNotAppendProblemAfterResponseStarted(t *testing.T) {
	gin.SetMode(gin.TestMode)
	var output bytes.Buffer
	router := gin.New()
	router.Use(gintransport.Recovery(testLogger(t, &output)))
	router.GET("/partial", func(c *gin.Context) {
		c.String(http.StatusOK, "partial")
		panic("after write")
	})
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/partial", nil))
	if recorder.Code != http.StatusOK || recorder.Body.String() != "partial" {
		t.Fatalf("response = %d %q", recorder.Code, recorder.Body.String())
	}
}

func TestAccessLogContainsBoundedRouteAndRequestID(t *testing.T) {
	gin.SetMode(gin.TestMode)
	var output bytes.Buffer
	router := gin.New()
	router.Use(gintransport.RequestID(), gintransport.AccessLog(testLogger(t, &output)))
	router.GET("/users/:id", func(c *gin.Context) { c.Status(http.StatusAccepted) })
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/users/42", nil)
	request.RemoteAddr = "203.0.113.42:1234"
	request.Header.Set("X-Request-ID", "req-log")
	router.ServeHTTP(recorder, request)

	var entry map[string]any
	if err := json.Unmarshal(output.Bytes(), &entry); err != nil {
		t.Fatal(err)
	}
	if entry["method"] != http.MethodGet || entry["route"] != "/users/:id" ||
		entry["request_id"] != "req-log" || entry["status"] != float64(http.StatusAccepted) {
		t.Fatalf("entry = %#v", entry)
	}
	if _, ok := entry["client_ip"]; ok || strings.Contains(output.String(), "203.0.113.42") {
		t.Fatalf("access log contains client address: %s", output.String())
	}
}

func TestCORSValidatesOriginsAndHandlesPreflight(t *testing.T) {
	if _, err := gintransport.CORS(gintransport.CORSConfig{}); err == nil {
		t.Fatal("CORS() error = nil for empty origins")
	}
	if _, err := gintransport.CORS(gintransport.CORSConfig{
		AllowOrigins:     []string{"*"},
		AllowCredentials: true,
	}); err == nil {
		t.Fatal("CORS() error = nil for wildcard origin with credentials")
	}
	middleware, err := gintransport.CORS(gintransport.CORSConfig{AllowOrigins: []string{"https://admin.example.com"}})
	if err != nil {
		t.Fatal(err)
	}
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(middleware)
	router.GET("/resource", func(c *gin.Context) { c.Status(http.StatusOK) })
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodOptions, "/resource", nil)
	request.Header.Set("Origin", "https://admin.example.com")
	request.Header.Set("Access-Control-Request-Method", http.MethodGet)
	router.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusNoContent || recorder.Header().Get("Access-Control-Allow-Origin") != "https://admin.example.com" {
		t.Fatalf("preflight = %d headers=%v", recorder.Code, recorder.Header())
	}
}
