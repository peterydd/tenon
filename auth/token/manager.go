package token

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/peterydd/tenon/auth"
)

// Issued contains a signed access token and its validity window.
type Issued struct {
	Token               string
	IssuedAt, ExpiresAt time.Time
}

// Manager signs and verifies Ed25519 access tokens.
type Manager struct {
	config Config
	clock  func() time.Time
}

var _ auth.AccessVerifier = (*Manager)(nil)

type operationError struct {
	operation string
	cause     error
}

func (e *operationError) Error() string { return e.operation + " access token" }
func (e *operationError) Unwrap() error { return e.cause }

// New validates and copies all key material before constructing a Manager.
func New(config Config, opts ...Option) (*Manager, error) {
	if err := config.normalizeAndValidate(); err != nil {
		return nil, err
	}
	o := options{clock: time.Now}
	for _, option := range opts {
		if option == nil {
			return nil, errors.New("nil token option")
		}
		if err := option(&o); err != nil {
			return nil, err
		}
	}
	return &Manager{config: config.clone(), clock: o.clock}, nil
}

type accessClaims struct {
	SessionID string `json:"sid"`
	jwt.RegisteredClaims
}

// Issue signs a minimal access token for canonical UUIDv7 identifiers.
func (m *Manager) Issue(ctx context.Context, subjectID, sessionID string) (Issued, error) {
	if ctx == nil {
		return Issued{}, &operationError{"issue", errors.New("nil context")}
	}
	if err := ctx.Err(); err != nil {
		return Issued{}, &operationError{"issue", err}
	}
	if !canonicalV7(subjectID) || !canonicalV7(sessionID) {
		return Issued{}, &operationError{"issue", errors.New("invalid identifier")}
	}
	id, err := uuid.NewV7()
	if err != nil {
		return Issued{}, &operationError{"issue", err}
	}
	now := m.clock().UTC().Truncate(time.Second)
	exp := now.Add(m.config.TTL).Truncate(time.Second)
	claims := accessClaims{SessionID: sessionID, RegisteredClaims: jwt.RegisteredClaims{
		Issuer: m.config.Issuer, Audience: jwt.ClaimStrings(m.config.Audiences), Subject: subjectID, ID: id.String(),
		IssuedAt: jwt.NewNumericDate(now), NotBefore: jwt.NewNumericDate(now), ExpiresAt: jwt.NewNumericDate(exp),
	}}
	token := jwt.NewWithClaims(jwt.SigningMethodEdDSA, claims)
	token.Header["kid"] = m.config.ActiveKeyID
	raw, err := token.SignedString(m.config.PrivateKey)
	if err != nil {
		return Issued{}, &operationError{"issue", err}
	}
	return Issued{Token: raw, IssuedAt: now, ExpiresAt: exp}, nil
}

// Verify validates the method, signature, claims and identifier format.
func (m *Manager) Verify(ctx context.Context, raw string) (auth.Credential, error) {
	if ctx == nil {
		return auth.Credential{}, &operationError{"verify", errors.New("nil context")}
	}
	if err := ctx.Err(); err != nil {
		return auth.Credential{}, &operationError{"verify", err}
	}
	if len(raw) == 0 || len(raw) > 8192 {
		return auth.Credential{}, &operationError{"verify", errors.New("invalid token size")}
	}
	claims := &accessClaims{}
	parser := jwt.NewParser(
		jwt.WithValidMethods([]string{jwt.SigningMethodEdDSA.Alg()}),
		jwt.WithExpirationRequired(), jwt.WithIssuer(m.config.Issuer), jwt.WithAudience(m.config.Audiences...),
		jwt.WithLeeway(m.config.Leeway), jwt.WithTimeFunc(m.clock), jwt.WithIssuedAt(),
	)
	_, err := parser.ParseWithClaims(raw, claims, func(token *jwt.Token) (any, error) {
		if token.Method.Alg() != jwt.SigningMethodEdDSA.Alg() {
			return nil, errors.New("invalid token method")
		}
		id, ok := token.Header["kid"].(string)
		if !ok || !validKeyID(id) {
			return nil, errors.New("invalid token key id")
		}
		key, ok := m.config.PublicKeys[id]
		if !ok {
			return nil, errors.New("unknown token key id")
		}
		return key, nil
	})
	if err != nil {
		return auth.Credential{}, &operationError{"verify", err}
	}
	if claims.IssuedAt == nil || claims.NotBefore == nil || claims.ExpiresAt == nil || claims.ID == "" || claims.SessionID == "" || !canonicalV7(claims.Subject) || !canonicalV7(claims.SessionID) || !canonicalV7(claims.ID) || claims.IssuedAt.After(claims.NotBefore.Time) || claims.NotBefore.After(claims.ExpiresAt.Time) {
		return auth.Credential{}, &operationError{"verify", errors.New("invalid token claims")}
	}
	credential, err := auth.NewCredential(claims.Subject, claims.SessionID, claims.ID, claims.IssuedAt.Time, claims.ExpiresAt.Time)
	if err != nil {
		return auth.Credential{}, &operationError{"verify", fmt.Errorf("invalid claims: %w", err)}
	}
	return credential, nil
}

func canonicalV7(s string) bool {
	id, err := uuid.Parse(s)
	return err == nil && id.Version() == 7 && id.Variant() == uuid.RFC4122 && id.String() == s
}
