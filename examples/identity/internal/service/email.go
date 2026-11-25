package service

import (
	"errors"
	"net/mail"
	"strings"
)

func normalizeEmail(value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" || len(value) > 320 {
		return "", errors.New("invalid email")
	}
	parsed, err := mail.ParseAddress(value)
	if err != nil || parsed.Name != "" || parsed.Address != value {
		return "", errors.New("invalid email")
	}
	normalized := strings.ToLower(value)
	if len(normalized) > 320 {
		return "", errors.New("invalid email")
	}
	return normalized, nil
}
