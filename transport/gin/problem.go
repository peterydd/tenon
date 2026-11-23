package gintransport

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/peterydd/tenon/apperr"
)

// Problem is a client-safe RFC 9457-like error response.
type Problem struct {
	Type      string `json:"type"`
	Title     string `json:"title"`
	Status    int    `json:"status"`
	Detail    string `json:"detail,omitempty"`
	RequestID string `json:"request_id"`
}

// Abort attaches err to c and prevents remaining handlers from running.
func Abort(c *gin.Context, err error) {
	if err == nil {
		err = errors.New("request aborted without an error")
	}
	_ = c.Error(err)
	c.Abort()
}

// ErrorHandler writes the last attached error when no response has been written.
func ErrorHandler() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Next()
		if c.Writer.Written() || len(c.Errors) == 0 {
			return
		}
		writeProblem(c, c.Errors.Last().Err)
	}
}

func writeProblem(c *gin.Context, err error) {
	problem := Problem{
		Type:      "internal_error",
		Title:     "Internal Server Error",
		Status:    http.StatusInternalServerError,
		Detail:    "An unexpected error occurred",
		RequestID: requestIDValue(c),
	}
	if applicationError, ok := apperr.As(err); ok {
		problem.Type = applicationError.Code
		problem.Title = applicationError.Title
		problem.Status = applicationError.Status
		problem.Detail = applicationError.Detail
	}
	c.AbortWithStatusJSON(problem.Status, problem)
}
