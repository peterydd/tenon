package apperr

import (
	"errors"
	"fmt"
	"strings"
)

type Error struct {
	Code   string
	Status int
	Title  string
	Detail string
	cause  error
}

func New(code string, status int, title, detail string) (*Error, error) {
	return build(nil, code, status, title, detail)
}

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

func As(err error) (*Error, bool) {
	var target *Error
	if !errors.As(err, &target) {
		return nil, false
	}
	return target, true
}
