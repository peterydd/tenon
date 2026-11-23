package apperr_test

import (
	"errors"
	"testing"

	"github.com/peterydd/tenon/apperr"
)

func TestWrapPreservesCauseAndSafeFields(t *testing.T) {
	cause := errors.New("duplicate key value violates users_email_key")
	err, buildErr := apperr.Wrap(cause, "user_conflict", 409, "User conflict", "email is already registered")
	if buildErr != nil {
		t.Fatal(buildErr)
	}
	if !errors.Is(err, cause) {
		t.Fatal("wrapped error does not preserve cause")
	}
	got, ok := apperr.As(err)
	if !ok {
		t.Fatal("As() did not recognize application error")
	}
	if got.Code != "user_conflict" || got.Status != 409 || got.Title != "User conflict" || got.Detail != "email is already registered" {
		t.Fatalf("unexpected fields: %#v", got)
	}
}

func TestAsReturnsFalseForOrdinaryError(t *testing.T) {
	if _, ok := apperr.As(errors.New("plain")); ok {
		t.Fatal("As() = true for ordinary error")
	}
}

func TestNewRejectsInvalidInput(t *testing.T) {
	cases := []struct {
		name   string
		code   string
		status int
	}{
		{name: "empty code", status: 400},
		{name: "status below range", code: "bad", status: 99},
		{name: "status above range", code: "bad", status: 600},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := apperr.New(tc.code, tc.status, "title", "detail"); err == nil {
				t.Fatal("New() error = nil")
			}
		})
	}
}
