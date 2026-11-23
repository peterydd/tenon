package gintransport_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/peterydd/tenon/apperr"
	gintransport "github.com/peterydd/tenon/transport/gin"
)

func TestProblemWritesSafeApplicationError(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(gintransport.RequestID(), gintransport.ErrorHandler())
	router.GET("/validate", func(c *gin.Context) {
		err, buildErr := apperr.New("validation_error", http.StatusBadRequest, "Request validation failed", "email is required")
		if buildErr != nil {
			t.Fatal(buildErr)
		}
		gintransport.Abort(c, err)
	})

	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/validate", nil)
	request.Header.Set("X-Request-ID", "req-123")
	router.ServeHTTP(recorder, request)

	var problem gintransport.Problem
	if err := json.Unmarshal(recorder.Body.Bytes(), &problem); err != nil {
		t.Fatal(err)
	}
	if recorder.Code != http.StatusBadRequest || problem.Type != "validation_error" ||
		problem.Title != "Request validation failed" || problem.Detail != "email is required" ||
		problem.RequestID != "req-123" {
		t.Fatalf("response = %d %#v", recorder.Code, problem)
	}
}

func TestProblemHidesInternalError(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(gintransport.RequestID(), gintransport.ErrorHandler())
	router.GET("/fail", func(c *gin.Context) {
		gintransport.Abort(c, errors.New("database password=private"))
	})

	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/fail", nil))
	if recorder.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d", recorder.Code)
	}
	body := recorder.Body.String()
	if strings.Contains(body, "database") || strings.Contains(body, "private") {
		t.Fatalf("internal cause leaked: %s", body)
	}
	var problem gintransport.Problem
	if err := json.Unmarshal(recorder.Body.Bytes(), &problem); err != nil {
		t.Fatal(err)
	}
	if problem.Type != "internal_error" || problem.RequestID == "" {
		t.Fatalf("problem = %#v", problem)
	}
}
