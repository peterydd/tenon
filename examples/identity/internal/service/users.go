package service

import (
	"context"
	"errors"
	"log/slog"
	"net/mail"
	"reflect"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/peterydd/tenon/apperr"
	"github.com/peterydd/tenon/auth"
	"github.com/peterydd/tenon/auth/password"
	gormdb "github.com/peterydd/tenon/database/gorm"
	"github.com/peterydd/tenon/logging"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
	"go.opentelemetry.io/otel/trace/noop"
)

const (
	defaultUserPageLimit = 50
	maxUserPageLimit     = 100
	adminRoleKey         = "admin"
)

// Page describes a bounded user-list page.
type Page struct {
	Limit  int
	Offset int
}

// User is the safe public representation of an identity account.
type User struct {
	ID        string
	Email     string
	Status    string
	CreatedAt time.Time
	UpdatedAt time.Time
	Roles     []Role
}

// Role is a safe RBAC role representation.
type Role struct {
	ID          string
	Key         string
	Name        string
	Description string
}

// Permission is a fixed RBAC permission catalog entry.
type Permission struct {
	ID          string
	Key         string
	Description string
}

// UserCreateRecord contains persistence data for a newly-created user.
// PasswordHash is repository input only and is never returned in User.
type UserCreateRecord struct {
	ID           string
	Email        string
	PasswordHash string
	Status       string
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// UserRepository persists users and RBAC management state.
type UserRepository interface {
	CreateUser(context.Context, UserCreateRecord) (User, error)
	GetUser(context.Context, string) (User, error)
	ListUsers(context.Context, Page) ([]User, error)
	UpdateEmail(context.Context, string, string, time.Time) (User, error)
	DisableUser(context.Context, string, time.Time) error
	ReplaceRoles(context.Context, string, []string, time.Time) error
	ListRoles(context.Context) ([]Role, error)
	ListPermissions(context.Context) ([]Permission, error)
	BootstrapAdmin(context.Context, UserCreateRecord, string) (User, error)
}

type userOptions struct {
	logger         *slog.Logger
	tracerProvider trace.TracerProvider
	clock          func() time.Time
	idGenerator    func() (string, error)
}

// UserOption customizes a UserService.
type UserOption func(*userOptions) error

// WithUserLogger supplies the structured management logger.
func WithUserLogger(logger *slog.Logger) UserOption {
	return func(options *userOptions) error {
		if logger == nil {
			return errors.New("nil user logger")
		}
		options.logger = logger
		return nil
	}
}

// WithUserTracerProvider supplies the management tracer provider.
func WithUserTracerProvider(provider trace.TracerProvider) UserOption {
	return func(options *userOptions) error {
		if nilUserDependency(provider) {
			return errors.New("nil user tracer provider")
		}
		options.tracerProvider = provider
		return nil
	}
}

// WithUserClock supplies the clock used for management state transitions.
func WithUserClock(clock func() time.Time) UserOption {
	return func(options *userOptions) error {
		if clock == nil {
			return errors.New("nil user clock")
		}
		options.clock = clock
		return nil
	}
}

// WithUserIDGenerator supplies the application UUID generator.
func WithUserIDGenerator(generator func() (string, error)) UserOption {
	return func(options *userOptions) error {
		if generator == nil {
			return errors.New("nil user id generator")
		}
		options.idGenerator = generator
		return nil
	}
}

func defaultUserOptions() userOptions {
	return userOptions{logger: slog.Default(), tracerProvider: noop.NewTracerProvider(), clock: time.Now, idGenerator: newUserUUIDv7}
}

// UserService applies validation, hashing, safe error mapping, and audit policy
// to user and RBAC management operations.
type UserService struct {
	repository  UserRepository
	hasher      *password.Hasher
	recorder    auth.Recorder
	logger      *slog.Logger
	tracer      trace.Tracer
	clock       func() time.Time
	idGenerator func() (string, error)
}

// NewUserService constructs a management service over a repository.
func NewUserService(repository UserRepository, hasher *password.Hasher, recorder auth.Recorder, options ...UserOption) (*UserService, error) {
	if nilUserDependency(repository) {
		return nil, errors.New("user repository is required")
	}
	if hasher == nil {
		return nil, errors.New("user password hasher is required")
	}
	if nilUserDependency(recorder) {
		return nil, errors.New("user recorder is required")
	}
	o := defaultUserOptions()
	for _, option := range options {
		if option == nil {
			return nil, errors.New("nil user option")
		}
		if err := option(&o); err != nil {
			return nil, err
		}
	}
	return &UserService{repository: repository, hasher: hasher, recorder: recorder, logger: o.logger, tracer: o.tracerProvider.Tracer("tenon/identity/users"), clock: o.clock, idGenerator: o.idGenerator}, nil
}

// Create creates an active user after normalizing and hashing its credentials.
func (s *UserService) Create(ctx context.Context, email, plaintextPassword string) (User, error) {
	if err := validUserContext(ctx); err != nil {
		return User{}, s.userFailure(ctx, "user_create", userValidationError(err), "")
	}
	normalized, err := validateUserEmail(email)
	if err != nil {
		return User{}, s.userFailure(ctx, "user_create", userValidationError(err), "")
	}
	if err := validateUserPassword(plaintextPassword); err != nil {
		return User{}, s.userFailure(ctx, "user_create", userValidationError(err), "")
	}
	id, err := s.nextUserID()
	if err != nil {
		return User{}, s.userFailure(ctx, "user_create", userInternalError(err), "")
	}
	hash, err := s.hasher.Hash(plaintextPassword)
	if err != nil {
		return User{}, s.userFailure(ctx, "user_create", userUnavailableError(err), "")
	}
	now := s.clock().UTC()
	created, err := s.repository.CreateUser(ctx, UserCreateRecord{ID: id, Email: normalized, PasswordHash: hash, Status: "active", CreatedAt: now, UpdatedAt: now})
	if err != nil {
		return User{}, s.userFailure(ctx, "user_create", mapUserRepositoryError(err, false), id)
	}
	s.observeUser(ctx, "user_create", "success", created.ID)
	return safeUser(created), nil
}

// Get returns one safe user representation.
func (s *UserService) Get(ctx context.Context, id string) (User, error) {
	if err := validUserContext(ctx); err != nil {
		return User{}, s.userFailure(ctx, "user_update", userValidationError(err), id)
	}
	if !canonicalUserID(id) {
		return User{}, s.userFailure(ctx, "user_update", userValidationError(errors.New("user id is invalid")), id)
	}
	got, err := s.repository.GetUser(ctx, id)
	if err != nil {
		return User{}, s.userFailure(ctx, "user_update", mapUserRepositoryError(err, true), id)
	}
	s.observeUser(ctx, "user_update", "success", id)
	return safeUser(got), nil
}

// List returns a stable, bounded page of users.
func (s *UserService) List(ctx context.Context, page Page) ([]User, error) {
	if err := validUserContext(ctx); err != nil {
		return nil, s.userFailure(ctx, "user_update", userValidationError(err), "")
	}
	page, err := normalizeUserPage(page)
	if err != nil {
		return nil, s.userFailure(ctx, "user_update", userValidationError(err), "")
	}
	users, err := s.repository.ListUsers(ctx, page)
	if err != nil {
		return nil, s.userFailure(ctx, "user_update", mapUserRepositoryError(err, false), "")
	}
	result := make([]User, len(users))
	for i := range users {
		result[i] = safeUser(users[i])
	}
	s.observeUser(ctx, "user_update", "success", "")
	return result, nil
}

// UpdateEmail changes an account's normalized email.
func (s *UserService) UpdateEmail(ctx context.Context, id, email string) (User, error) {
	if err := validUserContext(ctx); err != nil {
		return User{}, s.userFailure(ctx, "user_update", userValidationError(err), id)
	}
	if !canonicalUserID(id) {
		return User{}, s.userFailure(ctx, "user_update", userValidationError(errors.New("user id is invalid")), id)
	}
	normalized, err := validateUserEmail(email)
	if err != nil {
		return User{}, s.userFailure(ctx, "user_update", userValidationError(err), id)
	}
	got, err := s.repository.UpdateEmail(ctx, id, normalized, s.clock().UTC())
	if err != nil {
		return User{}, s.userFailure(ctx, "user_update", mapUserRepositoryError(err, true), id)
	}
	s.observeUser(ctx, "user_update", "success", id)
	return safeUser(got), nil
}

// Disable marks an account disabled and revokes every active session atomically.
func (s *UserService) Disable(ctx context.Context, id string) error {
	if err := validUserContext(ctx); err != nil {
		return s.userFailure(ctx, "user_disable", userValidationError(err), id)
	}
	if !canonicalUserID(id) {
		return s.userFailure(ctx, "user_disable", userValidationError(errors.New("user id is invalid")), id)
	}
	if err := s.repository.DisableUser(ctx, id, s.clock().UTC()); err != nil {
		return s.userFailure(ctx, "user_disable", mapUserRepositoryError(err, true), id)
	}
	s.observeUser(ctx, "user_disable", "success", id)
	return nil
}

// ReplaceRoles atomically replaces all roles assigned to a user.
func (s *UserService) ReplaceRoles(ctx context.Context, id string, roleIDs []string) error {
	if err := validUserContext(ctx); err != nil {
		return s.userFailure(ctx, "role_replace", userValidationError(err), id)
	}
	if !canonicalUserID(id) {
		return s.userFailure(ctx, "role_replace", userValidationError(errors.New("user id is invalid")), id)
	}
	unique := make([]string, 0, len(roleIDs))
	seen := make(map[string]struct{}, len(roleIDs))
	for _, roleID := range roleIDs {
		if !canonicalUserID(roleID) {
			return s.userFailure(ctx, "role_replace", userValidationError(errors.New("role id is invalid")), id)
		}
		if _, ok := seen[roleID]; ok {
			continue
		}
		seen[roleID] = struct{}{}
		unique = append(unique, roleID)
	}
	if err := s.repository.ReplaceRoles(ctx, id, unique, s.clock().UTC()); err != nil {
		return s.userFailure(ctx, "role_replace", mapUserRepositoryError(err, true), id)
	}
	s.observeUser(ctx, "role_replace", "success", id)
	return nil
}

// ListRoles returns the fixed role catalog.
func (s *UserService) ListRoles(ctx context.Context) ([]Role, error) {
	if err := validUserContext(ctx); err != nil {
		return nil, s.userFailure(ctx, "user_update", userValidationError(err), "")
	}
	roles, err := s.repository.ListRoles(ctx)
	if err != nil {
		return nil, s.userFailure(ctx, "user_update", mapUserRepositoryError(err, false), "")
	}
	s.observeUser(ctx, "user_update", "success", "")
	return append([]Role(nil), roles...), nil
}

// ListPermissions returns the fixed permission catalog.
func (s *UserService) ListPermissions(ctx context.Context) ([]Permission, error) {
	if err := validUserContext(ctx); err != nil {
		return nil, s.userFailure(ctx, "user_update", userValidationError(err), "")
	}
	permissions, err := s.repository.ListPermissions(ctx)
	if err != nil {
		return nil, s.userFailure(ctx, "user_update", mapUserRepositoryError(err, false), "")
	}
	s.observeUser(ctx, "user_update", "success", "")
	return append([]Permission(nil), permissions...), nil
}

// BootstrapAdmin creates the initial administrator and assigns the fixed admin role.
func (s *UserService) BootstrapAdmin(ctx context.Context, email, plaintextPassword string) (User, error) {
	if err := validUserContext(ctx); err != nil {
		return User{}, s.userFailure(ctx, "bootstrap", userValidationError(err), "")
	}
	normalized, err := validateUserEmail(email)
	if err != nil {
		return User{}, s.userFailure(ctx, "bootstrap", userValidationError(err), "")
	}
	if err := validateUserPassword(plaintextPassword); err != nil {
		return User{}, s.userFailure(ctx, "bootstrap", userValidationError(err), "")
	}
	id, err := s.nextUserID()
	if err != nil {
		return User{}, s.userFailure(ctx, "bootstrap", userInternalError(err), "")
	}
	hash, err := s.hasher.Hash(plaintextPassword)
	if err != nil {
		return User{}, s.userFailure(ctx, "bootstrap", userUnavailableError(err), "")
	}
	now := s.clock().UTC()
	got, err := s.repository.BootstrapAdmin(ctx, UserCreateRecord{ID: id, Email: normalized, PasswordHash: hash, Status: "active", CreatedAt: now, UpdatedAt: now}, adminRoleKey)
	if err != nil {
		return User{}, s.userFailure(ctx, "bootstrap", mapUserRepositoryError(err, false), id)
	}
	s.observeUser(ctx, "bootstrap", "success", got.ID)
	return safeUser(got), nil
}

func (s *UserService) nextUserID() (string, error) {
	id, err := s.idGenerator()
	if err != nil {
		return "", err
	}
	if !canonicalUserID(id) {
		return "", errors.New("invalid generated identifier")
	}
	return id, nil
}

func (s *UserService) observeUser(ctx context.Context, operation, outcome, userID string) {
	s.recorder.ObserveAuth(operation, outcome)
	if ctx == nil {
		ctx = context.Background()
	}
	attributes := []attribute.KeyValue{attribute.String("operation", operation), attribute.String("outcome", outcome)}
	if canonicalUserID(userID) {
		attributes = append(attributes, attribute.String("user_id", userID))
	}
	_, span := s.tracer.Start(ctx, "identity.users."+operation, trace.WithAttributes(attributes...))
	span.End()
	logger := logging.FromContext(ctx, s.logger)
	if canonicalUserID(userID) {
		logger.Info("identity management", "operation", operation, "outcome", outcome, "user_id", userID)
	} else {
		logger.Info("identity management", "operation", operation, "outcome", outcome)
	}
}

func (s *UserService) userFailure(ctx context.Context, operation string, err error, userID string) error {
	outcome := "error"
	if app, ok := apperr.As(err); ok {
		switch app.Code {
		case codeValidation:
			outcome = "invalid"
		case "email_conflict":
			outcome = "conflict"
		case "user_not_found":
			outcome = "missing"
		}
	}
	s.observeUser(ctx, operation, outcome, userID)
	return err
}

func safeUser(user User) User {
	user.Roles = append([]Role(nil), user.Roles...)
	return user
}

func validateUserEmail(value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" || len(value) > 320 {
		return "", errors.New("email is invalid")
	}
	parsed, err := mail.ParseAddress(value)
	if err != nil || parsed.Name != "" || parsed.Address != value {
		return "", errors.New("email is invalid")
	}
	return strings.ToLower(value), nil
}

func validateUserPassword(value string) error {
	if len(value) < 12 || len(value) > 128 {
		return errors.New("password length is invalid")
	}
	return nil
}

func normalizeUserPage(page Page) (Page, error) {
	if page.Limit == 0 {
		page.Limit = defaultUserPageLimit
	}
	if page.Limit < 1 || page.Limit > maxUserPageLimit {
		return Page{}, errors.New("page limit is invalid")
	}
	if page.Offset < 0 {
		return Page{}, errors.New("page offset is invalid")
	}
	return page, nil
}

func canonicalUserID(value string) bool {
	parsed, err := uuid.Parse(value)
	return err == nil && parsed.Version() == 7 && parsed.Variant() == uuid.RFC4122 && parsed.String() == value
}

func newUserUUIDv7() (string, error) {
	id, err := uuid.NewV7()
	if err != nil {
		return "", err
	}
	return id.String(), nil
}

func validUserContext(ctx context.Context) error {
	if ctx == nil {
		return errors.New("context is required")
	}
	return nil
}

func nilUserDependency(value any) bool {
	if value == nil {
		return true
	}
	rv := reflect.ValueOf(value)
	switch rv.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return rv.IsNil()
	}
	return false
}

func userValidationError(cause error) error {
	return safeWrap(cause, codeValidation, 400, "Validation error", "The request is invalid.")
}
func userInternalError(cause error) error {
	return safeWrap(cause, codeInternal, 500, "Internal error", "The user operation could not be completed.")
}
func userUnavailableError(cause error) error {
	return safeWrap(cause, codeUnavailable, 503, "Service unavailable", "The user service is temporarily unavailable.")
}
func userConflictError(cause error) error {
	return safeWrap(cause, "email_conflict", 409, "Email conflict", "The email is already in use.")
}
func userNotFoundError(cause error) error {
	return safeWrap(cause, "user_not_found", 404, "User not found", "The user does not exist.")
}

func mapUserRepositoryError(err error, notFound bool) error {
	switch gormdb.Classify(err) {
	case gormdb.ErrorNotFound:
		if notFound {
			return userNotFoundError(err)
		}
		return userInternalError(err)
	case gormdb.ErrorUniqueViolation:
		return userConflictError(err)
	default:
		return userUnavailableError(err)
	}
}
