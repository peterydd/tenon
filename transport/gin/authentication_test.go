package gintransport

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/peterydd/tenon/auth"
	"github.com/peterydd/tenon/logging"
)

type testVerifier struct {
	credential auth.Credential
	err        error
	tokens     []string
}

func (v *testVerifier) Verify(_ context.Context, token string) (auth.Credential, error) {
	v.tokens = append(v.tokens, token)
	if v.err != nil {
		return auth.Credential{}, v.err
	}
	return v.credential, nil
}

type testResolver struct {
	identity *auth.Identity
	err      error
	subject  string
	session  string
}

func (r *testResolver) Resolve(_ context.Context, subject, session string) (*auth.Identity, error) {
	r.subject, r.session = subject, session
	if r.err != nil {
		return nil, r.err
	}
	return r.identity, nil
}

type testRecorder struct {
	mu           sync.Mutex
	authCalls    [][2]string
	authorzCalls []string
}

func (r *testRecorder) ObserveAuth(operation, outcome string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.authCalls = append(r.authCalls, [2]string{operation, outcome})
}

func (r *testRecorder) ObserveAuthorization(outcome string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.authorzCalls = append(r.authorzCalls, outcome)
}

func testCredential(t *testing.T) auth.Credential {
	t.Helper()
	credential, err := auth.NewCredential("user-1", "session-1", "token-1", time.Unix(1, 0), time.Unix(2, 0))
	if err != nil {
		t.Fatal(err)
	}
	return credential
}

func testIdentity(t *testing.T, permissions ...string) *auth.Identity {
	t.Helper()
	identity, err := auth.NewIdentity("user-1", "session-1", permissions)
	if err != nil {
		t.Fatal(err)
	}
	return identity
}

func testMiddleware(t *testing.T, verifier auth.AccessVerifier, resolver auth.IdentityResolver, options ...AuthOption) *AuthMiddleware {
	t.Helper()
	middleware, err := NewAuthMiddleware(verifier, resolver, options...)
	if err != nil {
		t.Fatal(err)
	}
	return middleware
}

func performAuthRequest(router *gin.Engine, values ...string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodGet, "/resource", nil)
	for _, value := range values {
		request.Header.Add("Authorization", value)
	}
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	return recorder
}

func authRouter(middleware *AuthMiddleware) *gin.Engine {
	router := gin.New()
	router.Use(RequestID(), ErrorHandler(), middleware.Authenticate())
	router.GET("/resource", func(c *gin.Context) { c.Status(http.StatusNoContent) })
	return router
}

func TestAuthenticationInjectsIdentityAndUserIDContext(t *testing.T) {
	verifier := &testVerifier{credential: testCredential(t)}
	resolver := &testResolver{identity: testIdentity(t, "users.read")}
	middleware := testMiddleware(t, verifier, resolver)
	var loggedUserID string
	logger := slog.New(testHandler{onAttrs: func(attrs []slog.Attr) {
		for _, attr := range attrs {
			if attr.Key == "user_id" {
				loggedUserID = attr.Value.String()
			}
		}
	}})

	router := gin.New()
	router.Use(middleware.Authenticate())
	router.GET("/resource", func(c *gin.Context) {
		identity, ok := auth.IdentityFromContext(c.Request.Context())
		if !ok {
			t.Fatal("identity missing")
		}
		if identity.SubjectID() != "user-1" || identity.SessionID() != "session-1" {
			t.Fatalf("identity=%+v", identity)
		}
		logging.FromContext(c.Request.Context(), logger).Info("authenticated")
		c.Status(http.StatusNoContent)
	})

	if got := performAuthRequest(router, "Bearer token"); got.Code != http.StatusNoContent {
		t.Fatalf("status=%d body=%s", got.Code, got.Body)
	}
	if loggedUserID != "user-1" {
		t.Fatalf("logged user id=%q", loggedUserID)
	}
	if resolver.subject != "user-1" || resolver.session != "session-1" {
		t.Fatalf("resolver arguments=%q/%q", resolver.subject, resolver.session)
	}
}

func TestAuthenticationRejectsMalformedAuthorizationHeader(t *testing.T) {
	cases := []struct {
		name   string
		values []string
	}{
		{name: "missing"},
		{name: "multiple", values: []string{"Bearer one", "Bearer two"}},
		{name: "wrong scheme", values: []string{"Basic token"}},
		{name: "wrong casing", values: []string{"bearer token"}},
		{name: "empty token", values: []string{"Bearer "}},
		{name: "extra fields", values: []string{"Bearer one two"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			verifier := &testVerifier{credential: testCredential(t)}
			resolver := &testResolver{identity: testIdentity(t, "users.read")}
			recorder := &testRecorder{}
			response := performAuthRequest(authRouter(testMiddleware(t, verifier, resolver, WithAuthRecorder(recorder))), tc.values...)
			assertUnauthenticated(t, response)
			if len(verifier.tokens) != 0 {
				t.Fatalf("verifier called for malformed header: %v", verifier.tokens)
			}
		})
	}
}

func TestAuthenticationHidesVerifierAndResolverFailuresButRetainsCauses(t *testing.T) {
	for _, tc := range []struct {
		name       string
		verifier   error
		resolver   error
		wantRecord string
	}{
		{name: "verifier", verifier: errors.New("token sentinel"), wantRecord: "invalid"},
		{name: "resolver", resolver: errors.New("disabled user native text"), wantRecord: "resolver_error"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			verifier := &testVerifier{credential: testCredential(t), err: tc.verifier}
			resolver := &testResolver{identity: testIdentity(t, "users.read"), err: tc.resolver}
			recorder := &testRecorder{}
			middleware := testMiddleware(t, verifier, resolver, WithAuthRecorder(recorder))
			request := httptest.NewRequest(http.MethodGet, "/resource", nil)
			request.Header.Set("Authorization", "Bearer token")
			ginContext, _ := gin.CreateTestContext(httptest.NewRecorder())
			ginContext.Request = request
			middleware.Authenticate()(ginContext)
			if len(ginContext.Errors) != 1 {
				t.Fatalf("errors=%v", ginContext.Errors)
			}
			if tc.verifier != nil && !errors.Is(ginContext.Errors.Last().Err, tc.verifier) {
				t.Fatalf("verifier cause not retained: %v", ginContext.Errors.Last().Err)
			}
			if tc.resolver != nil && !errors.Is(ginContext.Errors.Last().Err, tc.resolver) {
				t.Fatalf("resolver cause not retained: %v", ginContext.Errors.Last().Err)
			}
			recorder.mu.Lock()
			recorder.authCalls = nil
			recorder.mu.Unlock()
			response := authRouter(middleware)
			result := performAuthRequest(response, "Bearer token")
			assertUnauthenticated(t, result)
			if strings.Contains(result.Body.String(), "sentinel") || strings.Contains(result.Body.String(), "native text") {
				t.Fatalf("unsafe response body=%s", result.Body.String())
			}
			if len(recorder.authCalls) != 1 || recorder.authCalls[0] != [2]string{"authentication", tc.wantRecord} {
				t.Fatalf("auth records=%v", recorder.authCalls)
			}
		})
	}
}

func TestAuthenticationRecordsSuccess(t *testing.T) {
	recorder := &testRecorder{}
	middleware := testMiddleware(t, &testVerifier{credential: testCredential(t)}, &testResolver{identity: testIdentity(t, "users.read")}, WithAuthRecorder(recorder))
	if response := performAuthRequest(authRouter(middleware), "Bearer token"); response.Code != http.StatusNoContent {
		t.Fatalf("status=%d", response.Code)
	}
	if len(recorder.authCalls) != 1 || recorder.authCalls[0] != [2]string{"authentication", "success"} {
		t.Fatalf("auth records=%v", recorder.authCalls)
	}
}

func TestAuthorizationRequiresAllExactPermissions(t *testing.T) {
	identity := testIdentity(t, "users.read", "users.write", "users.read_extra")
	middleware := testMiddleware(t, &testVerifier{credential: testCredential(t)}, &testResolver{identity: identity})
	allowed, err := middleware.RequirePermissions("users.read", "users.write")
	if err != nil {
		t.Fatal(err)
	}
	denied, err := middleware.RequirePermissions("users.read", "users.delete")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name    string
		handler gin.HandlerFunc
		status  int
		code    string
		bearer  bool
		outcome string
	}{
		{name: "allowed", handler: allowed, status: http.StatusNoContent, outcome: "allowed"},
		{name: "denied", handler: denied, status: http.StatusForbidden, code: "permission_denied", outcome: "denied"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			recorder := &testRecorder{}
			current := testMiddleware(t, &testVerifier{credential: testCredential(t)}, &testResolver{identity: identity}, WithAuthRecorder(recorder))
			handler := allowed
			if tc.name == "denied" {
				handler, _ = current.RequirePermissions("users.read", "users.delete")
			} else {
				handler, _ = current.RequirePermissions("users.read", "users.write")
			}
			router := gin.New()
			router.Use(ErrorHandler(), current.Authenticate(), handler)
			router.GET("/resource", func(c *gin.Context) { c.Status(http.StatusNoContent) })
			response := performAuthRequest(router, "Bearer token")
			if response.Code != tc.status {
				t.Fatalf("status=%d body=%s", response.Code, response.Body)
			}
			if tc.code != "" && !strings.Contains(response.Body.String(), tc.code) {
				t.Fatalf("body=%s", response.Body)
			}
			if response.Header().Get("WWW-Authenticate") != "" {
				t.Fatalf("unexpected challenge=%q", response.Header().Get("WWW-Authenticate"))
			}
			if len(recorder.authorzCalls) != 1 || recorder.authorzCalls[0] != tc.outcome {
				t.Fatalf("authorization records=%v", recorder.authorzCalls)
			}
		})
	}
}

func TestAuthorizationWithoutIdentityReturnsUnauthenticated(t *testing.T) {
	middleware := testMiddleware(t, &testVerifier{credential: testCredential(t)}, &testResolver{identity: testIdentity(t, "users.read")})
	handler, err := middleware.RequirePermissions("users.read")
	if err != nil {
		t.Fatal(err)
	}
	router := gin.New()
	router.Use(ErrorHandler(), handler)
	router.GET("/resource", func(c *gin.Context) { c.Status(http.StatusNoContent) })
	response := performAuthRequest(router)
	assertUnauthenticated(t, response)
}

func TestAuthMiddlewareRejectsNilAndInvalidConfiguration(t *testing.T) {
	credential := testCredential(t)
	resolver := &testResolver{identity: testIdentity(t, "users.read")}
	verifier := &testVerifier{credential: credential}
	for _, tc := range []struct {
		name string
		call func() error
	}{
		{name: "nil verifier", call: func() error { _, err := NewAuthMiddleware(nil, resolver); return err }},
		{name: "nil resolver", call: func() error { _, err := NewAuthMiddleware(verifier, nil); return err }},
		{name: "nil recorder", call: func() error { _, err := NewAuthMiddleware(verifier, resolver, WithAuthRecorder(nil)); return err }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.call(); err == nil {
				t.Fatal("expected constructor error")
			}
		})
	}
	middleware := testMiddleware(t, verifier, resolver)
	for _, permissions := range [][]string{{}, {"users"}, {"users.read", "bad"}, {"users..read"}} {
		if _, err := middleware.RequirePermissions(permissions...); err == nil {
			t.Fatalf("permissions %q accepted", permissions)
		}
	}
}

func assertUnauthenticated(t *testing.T, response *httptest.ResponseRecorder) {
	t.Helper()
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("status=%d body=%s", response.Code, response.Body)
	}
	if response.Header().Get("WWW-Authenticate") != "Bearer" {
		t.Fatalf("challenge=%q", response.Header().Get("WWW-Authenticate"))
	}
	if !strings.Contains(response.Body.String(), "unauthenticated") {
		t.Fatalf("body=%s", response.Body)
	}
}

type testHandler struct {
	onAttrs func([]slog.Attr)
}

func (h testHandler) Enabled(context.Context, slog.Level) bool { return true }

func (h testHandler) Handle(_ context.Context, record slog.Record) error {
	attrs := make([]slog.Attr, 0, record.NumAttrs())
	record.Attrs(func(attr slog.Attr) bool {
		attrs = append(attrs, attr)
		return true
	})
	h.onAttrs(attrs)
	return nil
}

func (h testHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	h.onAttrs(attrs)
	return h
}

func (h testHandler) WithGroup(string) slog.Handler { return h }
