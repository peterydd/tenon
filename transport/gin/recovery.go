package gintransport

import (
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"

	"github.com/gin-gonic/gin"

	"github.com/peterydd/tenon/logging"
)

// Recovery converts panics to safe internal errors and logs diagnostic stack data.
func Recovery(logger *slog.Logger) gin.HandlerFunc {
	return func(c *gin.Context) {
		defer func() {
			if recovered := recover(); recovered != nil {
				logging.FromContext(c.Request.Context(), logger).Error(
					"panic recovered",
					slog.String("panic_type", fmt.Sprintf("%T", recovered)),
					slog.String("stack", string(debug.Stack())),
				)
				c.Abort()
				if c.Writer.Written() {
					// The response is already committed, so preserve it instead of appending a problem body.
					return
				}
				writeProblem(c, errors.New("handler panic"))
			}
		}()
		c.Next()
	}
}
