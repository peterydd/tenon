package gintransport

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/peterydd/tenon/health"
)

type healthCheckResponse struct {
	Status health.Status `json:"status"`
}

type healthResponse struct {
	Status health.Status                  `json:"status"`
	Checks map[string]healthCheckResponse `json:"checks,omitempty"`
}

// RegisterHealthRoutes adds liveness and readiness endpoints to routes.
func RegisterHealthRoutes(routes gin.IRoutes, registry *health.Registry) error {
	if routes == nil {
		return errors.New("health routes must not be nil")
	}
	if registry == nil {
		return errors.New("health registry must not be nil")
	}
	routes.GET("/livez", func(c *gin.Context) {
		report := registry.Liveness()
		c.JSON(http.StatusOK, healthResponse{Status: report.Status})
	})
	routes.GET("/readyz", func(c *gin.Context) {
		report := registry.Readiness(c.Request.Context())
		checks := make(map[string]healthCheckResponse, len(report.Checks))
		for name, result := range report.Checks {
			checks[name] = healthCheckResponse{Status: result.Status}
		}
		status := http.StatusOK
		if report.Status != health.StatusUp {
			status = http.StatusServiceUnavailable
		}
		c.JSON(status, healthResponse{Status: report.Status, Checks: checks})
	})
	return nil
}
