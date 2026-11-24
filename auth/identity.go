package auth

import (
	"context"
	"fmt"
	"sort"
)

type identityContextKey struct{}

// Identity is an immutable authenticated principal and its permissions.
type Identity struct {
	subjectID     string
	sessionID     string
	permissions   []string
	permissionSet map[string]struct{}
}

// NewIdentity validates and constructs an immutable identity.
func NewIdentity(subjectID, sessionID string, permissions []string) (*Identity, error) {
	if subjectID == "" || sessionID == "" {
		return nil, fmt.Errorf("identity subject and session are required")
	}
	set := make(map[string]struct{}, len(permissions))
	for _, permission := range permissions {
		if !validPermission(permission) {
			return nil, fmt.Errorf("invalid permission %q", permission)
		}
		set[permission] = struct{}{}
	}
	values := make([]string, 0, len(set))
	for permission := range set {
		values = append(values, permission)
	}
	sort.Strings(values)
	return &Identity{subjectID: subjectID, sessionID: sessionID, permissions: values, permissionSet: set}, nil
}

func validPermission(permission string) bool {
	if len(permission) < 3 || len(permission) > 128 {
		return false
	}
	dot := false
	segmentStart := true
	for _, char := range []byte(permission) {
		switch {
		case char == '.':
			if segmentStart {
				return false
			}
			dot, segmentStart = true, true
		case char >= 'a' && char <= 'z', char >= '0' && char <= '9', char == '_':
			segmentStart = false
		default:
			return false
		}
	}
	return dot && !segmentStart
}

// SubjectID returns the identity subject identifier.
func (i *Identity) SubjectID() string { return i.subjectID }

// SessionID returns the identity session identifier.
func (i *Identity) SessionID() string { return i.sessionID }

// Permissions returns a copy of the sorted permission list.
func (i *Identity) Permissions() []string { return append([]string(nil), i.permissions...) }

// HasPermission reports whether permission exactly matches an assigned permission.
func (i *Identity) HasPermission(permission string) bool {
	_, ok := i.permissionSet[permission]
	return ok
}

// WithIdentity returns a child context carrying identity.
func WithIdentity(ctx context.Context, identity *Identity) context.Context {
	if ctx == nil || identity == nil {
		panic("auth: nil context or identity")
	}
	return context.WithValue(ctx, identityContextKey{}, identity)
}

// IdentityFromContext retrieves an explicitly attached identity.
func IdentityFromContext(ctx context.Context) (*Identity, bool) {
	if ctx == nil {
		panic("auth: nil context")
	}
	identity, ok := ctx.Value(identityContextKey{}).(*Identity)
	return identity, ok
}

// IdentityResolver loads an identity for a subject and session.
type IdentityResolver interface {
	Resolve(context.Context, string, string) (*Identity, error)
}
