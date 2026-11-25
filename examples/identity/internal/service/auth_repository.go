// Package service contains the Identity application service contracts.
package service

import (
	"context"
	"time"
)

// LoginUser is the account state needed by authentication.
type LoginUser struct {
	ID           string
	PasswordHash string
	Status       string
}

// FamilyInput identifies a newly created token family.
type FamilyInput struct {
	ID        string
	ExpiresAt time.Time
	CreatedAt time.Time
}

// RefreshInput identifies a newly created refresh token.
type RefreshInput struct {
	ID        string
	Digest    [32]byte
	CreatedAt time.Time
}

// RotationOutcome describes the result of a refresh-token rotation attempt.
type RotationOutcome string

const (
	// RotationInvalid indicates an unknown, expired, revoked, or otherwise invalid token.
	RotationInvalid RotationOutcome = "invalid"
	// RotationRotated indicates that a new token was committed.
	RotationRotated RotationOutcome = "rotated"
	// RotationReplay indicates that a used token replay revoked its family.
	RotationReplay RotationOutcome = "replay"
)

// RotationResult describes a refresh-token rotation attempt.
type RotationResult struct {
	Outcome         RotationOutcome
	UserID          string
	FamilyID        string
	FamilyExpiresAt time.Time
}

// AuthRepository persists login sessions and resolves live identities.
type AuthRepository interface {
	FindLoginUser(context.Context, string) (LoginUser, error)
	CreateLoginSession(context.Context, string, string, *string, FamilyInput, RefreshInput) error
	RotateRefresh(context.Context, [32]byte, RefreshInput, time.Time, func(string, string) error) (RotationResult, error)
	RevokeByDigest(context.Context, [32]byte, time.Time, string) error
	RevokeAll(context.Context, string, time.Time, string) error
}
