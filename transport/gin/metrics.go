package gintransport

import (
	"time"

	"github.com/gin-gonic/gin"

	tenonprom "github.com/peterydd/tenon/observability/prometheus"
)

// Metrics records bounded-label Prometheus metrics for Gin requests.
func Metrics(metrics *tenonprom.HTTPMetrics) gin.HandlerFunc {
	return func(c *gin.Context) {
		if metrics == nil {
			c.Next()
			return
		}
		started := time.Now()
		metrics.Begin()
		defer func() {
			route := c.FullPath()
			if route == "" {
				route = "unmatched"
			}
			metrics.Observe(c.Request.Method, route, c.Writer.Status(), time.Since(started))
		}()
		c.Next()
	}
}
