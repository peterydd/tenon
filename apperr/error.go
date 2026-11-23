// Package apperr defines errors with stable public fields and retained internal causes.
package apperr

import (
	"errors"
	"fmt"
	"strings"
)

// Error separates fields safe for clients from an optional diagnostic cause.
type Error struct {
	// Code is the stable machine-readable error identifier.
	Code string
	// Status is the suggested HTTP status code.
	Status int
	// Title is a short client-safe summary.
	Title string
	// Detail is a client-safe explanation of this occurrence.
	Detail string
	cause  error
}

// New constructs an application error without a diagnostic cause.
func New(code string, status int, title, detail string) (*Error, error) {
	return build(nil, code, status, title, detail)
}

// Wrap constructs an application error that retains cause for errors.Is and errors.As.
func Wrap(cause error, code string, status int, title, detail string) (*Error, error) {
	return build(cause, code, status, title, detail)
}

func build(cause error, code string, status int, title, detail string) (*Error, error) {
	if strings.TrimSpace(code) == "" {
		return nil, errors.New("application error code must not be empty")
	}
	if status < 100 || status > 599 {
		return nil, fmt.Errorf("application error status out of range: %d", status)
	}
	return &Error{Code: code, Status: status, Title: title, Detail: detail, cause: cause}, nil
}

func (e *Error) Error() string {
	if e.cause != nil {
		return fmt.Sprintf("%s: %v", e.Code, e.cause)
	}
	return e.Code
}

func (e *Error) Unwrap() error {
	return e.cause
}

// As extracts an application error from an error chain.
func As(err error) (*Error, bool) {
	var target *Error
	if !errors.As(err, &target) {
		return nil, false
	}
	return target, true
}
