package gintransport

import (
	"log/slog"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/peterydd/tenon/logging"
)

// AccessLog records one structured event after each request completes.
func AccessLog(logger *slog.Logger) gin.HandlerFunc {
	return func(c *gin.Context) {
		started := time.Now()
		c.Next()
		route := c.FullPath()
		if route == "" {
			route = "unmatched"
		}
		logging.FromContext(c.Request.Context(), logger).Info(
			"HTTP request",
			slog.String("method", c.Request.Method),
			slog.String("route", route),
			slog.Int("status", c.Writer.Status()),
			slog.Duration("duration", time.Since(started)),
			slog.String("client_ip", c.ClientIP()),
		)
	}
}
