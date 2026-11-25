package gintransport

import (
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"unicode"

	"github.com/gin-gonic/gin"

	"github.com/peterydd/tenon/apperr"
	"github.com/peterydd/tenon/auth"
	"github.com/peterydd/tenon/logging"
)

const authenticationOperation = "authentication"

type authOptions struct {
	recorder auth.Recorder
}

// AuthOption configures an AuthMiddleware during construction.
type AuthOption func(*authOptions) error

// WithAuthRecorder records authentication and authorization outcomes.
func WithAuthRecorder(recorder auth.Recorder) AuthOption {
	return func(options *authOptions) error {
		if isNilInterface(recorder) {
			return errors.New("auth recorder is nil")
		}
		options.recorder = recorder
		return nil
	}
}

// AuthMiddleware verifies access credentials and enforces identity permissions.
type AuthMiddleware struct {
	verifier auth.AccessVerifier
	resolver auth.IdentityResolver
	recorder auth.Recorder
}

// NewAuthMiddleware constructs authentication middleware with validated dependencies.
func NewAuthMiddleware(verifier auth.AccessVerifier, resolver auth.IdentityResolver, options ...AuthOption) (*AuthMiddleware, error) {
	if isNilInterface(verifier) {
		return nil, errors.New("access verifier is nil")
	}
	if isNilInterface(resolver) {
		return nil, errors.New("identity resolver is nil")
	}
	configured := authOptions{recorder: auth.NopRecorder{}}
	for _, option := range options {
		if option == nil {
			return nil, errors.New("auth option is nil")
		}
		if err := option(&configured); err != nil {
			return nil, fmt.Errorf("configure auth middleware: %w", err)
		}
	}
	return &AuthMiddleware{verifier: verifier, resolver: resolver, recorder: configured.recorder}, nil
}

// Authenticate verifies the request's bearer credential and attaches its identity.
func (m *AuthMiddleware) Authenticate() gin.HandlerFunc {
	return func(c *gin.Context) {
		if m == nil || c == nil || c.Request == nil {
			if m != nil {
				m.observeAuth("invalid")
			}
			abortAuthentication(c, nil)
			return
		}

		values := c.Request.Header.Values("Authorization")
		if len(values) == 0 {
			m.observeAuth("missing")
			abortAuthentication(c, nil)
			return
		}
		token, ok := bearerToken(values)
		if !ok {
			m.observeAuth("invalid")
			abortAuthentication(c, nil)
			return
		}

		requestContext := c.Request.Context()
		credential, err := m.verifier.Verify(requestContext, token)
		if err != nil {
			m.observeAuth("invalid")
			abortAuthentication(c, err)
			return
		}
		identity, err := m.resolver.Resolve(requestContext, credential.SubjectID(), credential.SessionID())
		if err != nil || identity == nil {
			m.observeAuth("resolver_error")
			if err == nil {
				err = errors.New("identity resolver returned nil identity")
			}
			abortAuthentication(c, err)
			return
		}

		requestContext = auth.WithIdentity(requestContext, identity)
		requestContext = logging.WithUserID(requestContext, identity.SubjectID())
		c.Request = c.Request.WithContext(requestContext)
		m.observeAuth("success")
		c.Next()
	}
}

// RequirePermissions returns middleware requiring every supplied exact permission.
func (m *AuthMiddleware) RequirePermissions(permissions ...string) (gin.HandlerFunc, error) {
	if m == nil {
		return nil, errors.New("auth middleware is nil")
	}
	if len(permissions) == 0 {
		return nil, errors.New("at least one permission is required")
	}
	if _, err := auth.NewIdentity("permission-check", "permission-check", permissions); err != nil {
		return nil, fmt.Errorf("invalid permission configuration: %w", err)
	}
	required := append([]string(nil), permissions...)
	return func(c *gin.Context) {
		if c == nil || c.Request == nil {
			m.observeAuthorization("denied")
			abortAuthentication(c, nil)
			return
		}
		identity, ok := auth.IdentityFromContext(c.Request.Context())
		if !ok || identity == nil {
			m.observeAuthorization("denied")
			abortAuthentication(c, nil)
			return
		}
		for _, permission := range required {
			if !identity.HasPermission(permission) {
				m.observeAuthorization("denied")
				abortPermissionDenied(c)
				return
			}
		}
		m.observeAuthorization("allowed")
		c.Next()
	}, nil
}

func (m *AuthMiddleware) observeAuth(outcome string) {
	if m != nil && m.recorder != nil {
		m.recorder.ObserveAuth(authenticationOperation, outcome)
	}
}

func (m *AuthMiddleware) observeAuthorization(outcome string) {
	if m != nil && m.recorder != nil {
		m.recorder.ObserveAuthorization(outcome)
	}
}

func bearerToken(values []string) (string, bool) {
	if len(values) != 1 {
		return "", false
	}
	parts := strings.Split(values[0], " ")
	if len(parts) != 2 || parts[0] != "Bearer" || parts[1] == "" || strings.IndexFunc(parts[1], unicode.IsSpace) >= 0 {
		return "", false
	}
	return parts[1], true
}

func abortAuthentication(c *gin.Context, cause error) {
	if c == nil {
		return
	}
	c.Header("WWW-Authenticate", "Bearer")
	var applicationError *apperr.Error
	if cause == nil {
		applicationError, _ = apperr.New("unauthenticated", http.StatusUnauthorized, "Unauthenticated", "Authentication is required")
	} else {
		applicationError, _ = apperr.Wrap(cause, "unauthenticated", http.StatusUnauthorized, "Unauthenticated", "Authentication is required")
	}
	Abort(c, applicationError)
}

func abortPermissionDenied(c *gin.Context) {
	if c == nil {
		return
	}
	applicationError, _ := apperr.New("permission_denied", http.StatusForbidden, "Permission denied", "You do not have permission to perform this action")
	Abort(c, applicationError)
}

func isNilInterface(value any) bool {
	if value == nil {
		return true
	}
	rv := reflect.ValueOf(value)
	switch rv.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return rv.IsNil()
	default:
		return false
	}
}
