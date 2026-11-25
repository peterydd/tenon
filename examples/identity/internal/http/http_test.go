package identityhttp

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/peterydd/tenon/auth"
	"github.com/peterydd/tenon/examples/identity/internal/service"
	gintransport "github.com/peterydd/tenon/transport/gin"
)

type testAuthService struct{}

func (testAuthService) Login(context.Context, string, string, string) (service.TokenPair, error) {
	return service.TokenPair{}, nil
}
func (testAuthService) Refresh(context.Context, string) (service.TokenPair, error) {
	return service.TokenPair{}, nil
}
func (testAuthService) Logout(context.Context, string) error    { return nil }
func (testAuthService) LogoutAll(context.Context, string) error { return nil }

type testUserService struct{}

func (testUserService) Get(context.Context, string) (service.User, error) { return service.User{}, nil }
func (testUserService) List(context.Context, service.Page) ([]service.User, error) {
	return nil, nil
}
func (testUserService) Create(context.Context, string, string) (service.User, error) {
	return service.User{}, nil
}
func (testUserService) UpdateEmail(context.Context, string, string) (service.User, error) {
	return service.User{}, nil
}
func (testUserService) Disable(context.Context, string) error                { return nil }
func (testUserService) ReplaceRoles(context.Context, string, []string) error { return nil }
func (testUserService) ListRoles(context.Context) ([]service.Role, error)    { return nil, nil }
func (testUserService) ListPermissions(context.Context) ([]service.Permission, error) {
	return nil, nil
}

type testVerifier struct{}

func (testVerifier) Verify(context.Context, string) (auth.Credential, error) {
	credential, err := auth.NewCredential(
		"019b14d8-0000-7000-8000-000000000001",
		"019b14d8-0000-7000-8000-000000000002",
		"019b14d8-0000-7000-8000-000000000003",
		time.Unix(1, 0), time.Unix(2, 0),
	)
	return credential, err
}

type testResolver struct{}

func (testResolver) Resolve(context.Context, string, string) (*auth.Identity, error) {
	return auth.NewIdentity("019b14d8-0000-7000-8000-000000000001", "019b14d8-0000-7000-8000-000000000002", []string{"users.read", "users.write", "roles.read", "permissions.read"})
}

func TestHandlerRejectsUnknownAndTrailingJSON(t *testing.T) {
	gin.SetMode(gin.TestMode)
	middleware, err := gintransport.NewAuthMiddleware(testVerifier{}, testResolver{})
	if err != nil {
		t.Fatal(err)
	}
	handler, err := New(testAuthService{}, testUserService{}, middleware)
	if err != nil {
		t.Fatal(err)
	}
	router := gin.New()
	router.Use(gintransport.RequestID(), gintransport.ErrorHandler())
	if err := handler.RegisterRoutes(router); err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/v1/auth/login", strings.NewReader(`{"email":"a@example.test","password":"123456789012","extra":true}`))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	if response.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, body = %s", response.Code, response.Body.String())
	}
}

func TestLogoutAlwaysSetsNoStore(t *testing.T) {
	gin.SetMode(gin.TestMode)
	middleware, err := gintransport.NewAuthMiddleware(testVerifier{}, testResolver{})
	if err != nil {
		t.Fatal(err)
	}
	handler, err := New(testAuthService{}, testUserService{}, middleware)
	if err != nil {
		t.Fatal(err)
	}
	router := gin.New()
	router.Use(gintransport.RequestID(), gintransport.ErrorHandler())
	if err := handler.RegisterRoutes(router); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name        string
		path        string
		contentType string
		body        string
		authorize   bool
		status      int
	}{
		{name: "logout success", path: "/v1/auth/logout", contentType: "application/json", body: `{"refresh_token":"refresh"}`, status: http.StatusNoContent},
		{name: "logout invalid body", path: "/v1/auth/logout", contentType: "", body: `{"refresh_token":"refresh"}`, status: http.StatusUnsupportedMediaType},
		{name: "logout all success", path: "/v1/auth/logout-all", authorize: true, status: http.StatusNoContent},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodPost, test.path, strings.NewReader(test.body))
			if test.contentType != "" {
				request.Header.Set("Content-Type", test.contentType)
			}
			if test.authorize {
				request.Header.Set("Authorization", "Bearer access")
			}
			response := httptest.NewRecorder()
			router.ServeHTTP(response, request)
			if response.Code != test.status {
				t.Fatalf("status = %d, want %d, body = %s", response.Code, test.status, response.Body.String())
			}
			if got := response.Header().Get("Cache-Control"); got != "no-store" {
				t.Fatalf("Cache-Control = %q, want no-store", got)
			}
		})
	}
}
