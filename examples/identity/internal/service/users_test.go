package service_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/peterydd/tenon/auth"
	"github.com/peterydd/tenon/auth/password"
	"github.com/peterydd/tenon/examples/identity/internal/service"
	"github.com/peterydd/tenon/logging"
	"go.opentelemetry.io/otel/attribute"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

type userRecorder struct{ operations []string }

func (r *userRecorder) ObserveAuth(operation, outcome string) {
	r.operations = append(r.operations, operation+":"+outcome)
}
func (r *userRecorder) ObserveAuthorization(string) {}

type userRepository struct {
	created service.UserCreateRecord
	users   []service.User
	roles   []service.Role
}

func (r *userRepository) CreateUser(_ context.Context, record service.UserCreateRecord) (service.User, error) {
	r.created = record
	return service.User{ID: record.ID, Email: record.Email, Status: record.Status, CreatedAt: record.CreatedAt, UpdatedAt: record.UpdatedAt}, nil
}
func (r *userRepository) GetUser(context.Context, string) (service.User, error) {
	return service.User{}, errors.New("not found")
}
func (r *userRepository) ListUsers(context.Context, service.Page) ([]service.User, error) {
	return r.users, nil
}
func (r *userRepository) UpdateEmail(context.Context, string, string, time.Time) (service.User, error) {
	return service.User{}, nil
}
func (r *userRepository) DisableUser(context.Context, string, time.Time) error            { return nil }
func (r *userRepository) ReplaceRoles(context.Context, string, []string, time.Time) error { return nil }
func (r *userRepository) ListRoles(context.Context) ([]service.Role, error)               { return r.roles, nil }
func (r *userRepository) ListPermissions(context.Context) ([]service.Permission, error) {
	return nil, nil
}
func (r *userRepository) BootstrapAdmin(_ context.Context, record service.UserCreateRecord, _ string) (service.User, error) {
	return service.User{ID: record.ID, Email: record.Email, Status: record.Status}, nil
}

var _ service.UserRepository = (*userRepository)(nil)
var _ auth.Recorder = (*userRecorder)(nil)

func testHasher(t *testing.T) *password.Hasher {
	t.Helper()
	h, err := password.New(password.Config{Memory: 8192, Iterations: 1, Parallelism: 1, SaltLength: 16, KeyLength: 16})
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func TestUserServiceCreateNormalizesAndNeverReturnsPassword(t *testing.T) {
	repo := &userRepository{}
	recorder := &userRecorder{}
	ids := []string{"019b14d8-0000-7000-8000-000000000010"}
	serviceUser, err := service.NewUserService(repo, testHasher(t), recorder, service.WithUserClock(func() time.Time { return time.Unix(0, 0).UTC() }), service.WithUserIDGenerator(func() (string, error) { id := ids[0]; ids = ids[1:]; return id, nil }))
	if err != nil {
		t.Fatal(err)
	}
	got, err := serviceUser.Create(context.Background(), " Person@Example.TEST ", strings.Repeat("p", 12))
	if err != nil {
		t.Fatal(err)
	}
	if got.Email != "person@example.test" || got.ID == "" {
		t.Fatalf("user=%+v", got)
	}
	if repo.created.PasswordHash == "" || repo.created.PasswordHash == strings.Repeat("p", 12) {
		t.Fatal("password was not hashed")
	}
	if strings.Contains(got.Email, repo.created.PasswordHash) {
		t.Fatal("response leaked password hash")
	}
	if len(recorder.operations) != 1 || recorder.operations[0] != "user_create:success" {
		t.Fatalf("operations=%v", recorder.operations)
	}
}

func TestUserServiceValidationPaginationAndCanonicalIDs(t *testing.T) {
	repo := &userRepository{}
	for i := 0; i < 3; i++ {
		repo.users = append(repo.users, service.User{ID: "019b14d8-0000-7000-8000-000000000010"})
	}
	s, err := service.NewUserService(repo, testHasher(t), auth.NopRecorder{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Create(context.Background(), "user@example.test", "short"); err == nil {
		t.Fatal("short password accepted")
	}
	if _, err := s.Get(context.Background(), "not-a-uuid"); err == nil {
		t.Fatal("noncanonical ID accepted")
	}
	if _, err := s.List(context.Background(), service.Page{Limit: 101}); err == nil {
		t.Fatal("limit above maximum accepted")
	}
	if _, err := s.List(context.Background(), service.Page{Offset: -1}); err == nil {
		t.Fatal("negative offset accepted")
	}
	if got, err := s.List(context.Background(), service.Page{}); err != nil || len(got) != len(repo.users) {
		t.Fatalf("users=%+v err=%v", got, err)
	}
}

func TestUserServiceRedactsInvalidIDsAndRecordsInvalidOutcome(t *testing.T) {
	repo := &userRepository{}
	recorder := &userRecorder{}
	var logs bytes.Buffer
	logger, err := logging.New(&logs, logging.Options{Format: logging.FormatJSON, Level: slog.LevelInfo})
	if err != nil {
		t.Fatal(err)
	}
	s, err := service.NewUserService(repo, testHasher(t), recorder, service.WithUserLogger(logger))
	if err != nil {
		t.Fatal(err)
	}
	maliciousID := "not-a-uuid\npassword=secret"
	if _, err := s.Get(context.Background(), maliciousID); err == nil {
		t.Fatal("invalid user ID unexpectedly accepted")
	}
	if len(recorder.operations) != 1 || recorder.operations[0] != "user_update:invalid" {
		t.Fatalf("operations=%v", recorder.operations)
	}
	if strings.Contains(logs.String(), maliciousID) || strings.Contains(logs.String(), "password=secret") {
		t.Fatalf("invalid ID leaked into logs: %s", logs.String())
	}
}

func TestUserServiceManagementSpanUsesRequestContextAndSafeAttributes(t *testing.T) {
	repo := &userRepository{users: []service.User{{ID: "019b14d8-0000-7000-8000-000000000010"}}}
	recorder := &userRecorder{}
	spanRecorder := tracetest.NewSpanRecorder()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spanRecorder))
	s, err := service.NewUserService(repo, testHasher(t), recorder, service.WithUserTracerProvider(provider))
	if err != nil {
		t.Fatal(err)
	}
	ctx := logging.WithRequestID(context.Background(), "request-123")
	parentCtx, parent := provider.Tracer("test").Start(ctx, "parent")
	if _, err := s.List(parentCtx, service.Page{}); err != nil {
		t.Fatal(err)
	}
	parent.End()
	ended := spanRecorder.Ended()
	if len(ended) != 2 {
		t.Fatalf("ended spans=%d", len(ended))
	}
	var management sdktrace.ReadOnlySpan
	for _, span := range ended {
		if span.Name() == "identity.users.user_update" {
			management = span
		}
	}
	if management == nil {
		t.Fatal("management span missing")
	}
	var parentSpan sdktrace.ReadOnlySpan
	for _, span := range ended {
		if span.Name() == "parent" {
			parentSpan = span
		}
	}
	if parentSpan == nil || management.Parent().SpanID() != parentSpan.SpanContext().SpanID() {
		t.Fatalf("management span parent=%s, parent=%s", management.Parent().SpanID(), parentSpan.SpanContext().SpanID())
	}
	attrs := management.Attributes()
	if !hasAttribute(attrs, "operation", "user_update") || !hasAttribute(attrs, "outcome", "success") {
		t.Fatalf("management attributes=%v", attrs)
	}
}

func hasAttribute(attrs []attribute.KeyValue, key, want string) bool {
	for _, attr := range attrs {
		if string(attr.Key) == key && attr.Value.AsString() == want {
			return true
		}
	}
	return false
}
