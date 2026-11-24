package auth

import (
	"context"
	"fmt"
	"time"
)

// Credential contains the identifiers and validity window of an access token.
type Credential struct {
	subjectID string
	sessionID string
	tokenID   string
	issuedAt  time.Time
	expiresAt time.Time
}

// NewCredential validates and constructs a credential.
func NewCredential(subjectID, sessionID, tokenID string, issuedAt, expiresAt time.Time) (Credential, error) {
	if subjectID == "" || sessionID == "" || tokenID == "" {
		return Credential{}, fmt.Errorf("credential identifiers are required")
	}
	if issuedAt.IsZero() || expiresAt.IsZero() || !expiresAt.After(issuedAt) {
		return Credential{}, fmt.Errorf("credential validity window is invalid")
	}
	return Credential{subjectID: subjectID, sessionID: sessionID, tokenID: tokenID, issuedAt: issuedAt, expiresAt: expiresAt}, nil
}

// SubjectID returns the credential subject identifier.
func (c Credential) SubjectID() string { return c.subjectID }

// SessionID returns the credential session identifier.
func (c Credential) SessionID() string { return c.sessionID }

// TokenID returns the credential token identifier.
func (c Credential) TokenID() string { return c.tokenID }

// IssuedAt returns the credential issue time.
func (c Credential) IssuedAt() time.Time { return c.issuedAt }

// ExpiresAt returns the credential expiration time.
func (c Credential) ExpiresAt() time.Time { return c.expiresAt }

// AccessVerifier verifies a raw access token.
type AccessVerifier interface {
	Verify(context.Context, string) (Credential, error)
}
