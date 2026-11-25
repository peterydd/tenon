package service

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"github.com/peterydd/tenon/auth"
	"github.com/peterydd/tenon/auth/password"
	"github.com/peterydd/tenon/auth/refresh"
	"github.com/peterydd/tenon/auth/token"
	"github.com/peterydd/tenon/logging"
	"gorm.io/gorm"
)

const (
	defaultFamilyTTL = 30 * 24 * time.Hour
	minimumFamilyTTL = time.Hour
	maximumFamilyTTL = 365 * 24 * time.Hour
	dummyPassword    = "tenon authentication dummy password"
)

// TokenPair contains the access and refresh credentials returned by login or refresh.
type TokenPair struct {
	// TokenType is the access-token scheme, currently Bearer.
	TokenType string
	// AccessToken is the signed access credential.
	AccessToken string
	// AccessExpiresAt is the absolute access-token expiry.
	AccessExpiresAt time.Time
	// RefreshToken is the one-time refresh credential.
	RefreshToken string
	// RefreshExpiresAt is the absolute refresh-family expiry.
	RefreshExpiresAt time.Time
}

// AuthService implements application-level authentication workflows.
type AuthService struct {
	repository  AuthRepository
	hasher      *password.Hasher
	tokens      *token.Manager
	limiter     auth.AttemptLimiter
	recorder    auth.Recorder
	config      AuthConfig
	logger      *slog.Logger
	tracer      trace.Tracer
	clock       func() time.Time
	idGenerator func() (string, error)
	dummyHash   string
}

// NewAuthService validates dependencies, policy, and the dummy verification hash.
func NewAuthService(repository AuthRepository, hasher *password.Hasher, tokens *token.Manager, limiter auth.AttemptLimiter, recorder auth.Recorder, config AuthConfig, options ...AuthOption) (*AuthService, error) {
	if nilDependency(repository) {
		return nil, errors.New("auth repository is required")
	}
	if hasher == nil {
		return nil, errors.New("auth password hasher is required")
	}
	if tokens == nil {
		return nil, errors.New("auth token manager is required")
	}
	if nilDependency(limiter) {
		return nil, errors.New("auth attempt limiter is required")
	}
	if nilDependency(recorder) {
		return nil, errors.New("auth recorder is required")
	}
	if config.FamilyTTL == 0 {
		config.FamilyTTL = defaultFamilyTTL
	}
	if config.FamilyTTL < minimumFamilyTTL || config.FamilyTTL > maximumFamilyTTL {
		return nil, errors.New("invalid auth family lifetime")
	}
	o := defaultAuthOptions()
	for _, option := range options {
		if option == nil {
			return nil, errors.New("nil auth option")
		}
		if err := option(&o); err != nil {
			return nil, err
		}
	}
	dummyHash, err := hasher.Hash(dummyPassword)
	if err != nil {
		return nil, errors.New("build authentication dummy hash")
	}
	return &AuthService{
		repository:  repository,
		hasher:      hasher,
		tokens:      tokens,
		limiter:     limiter,
		recorder:    recorder,
		config:      config,
		logger:      o.logger,
		tracer:      o.tracerProvider.Tracer("github.com/peterydd/tenon/examples/identity/internal/service"),
		clock:       o.clock,
		idGenerator: o.idGenerator,
		dummyHash:   dummyHash,
	}, nil
}

// Login verifies credentials and atomically creates a token family.
func (s *AuthService) Login(ctx context.Context, email, plaintextPassword, source string) (TokenPair, error) {
	if ctx == nil {
		return TokenPair{}, validationError("context is required")
	}
	ctx, span := s.startSpan(ctx, "login")
	defer span.End()
	if err := ctx.Err(); err != nil {
		s.record(ctx, span, "login", "error", "", "")
		return TokenPair{}, unavailableError(err)
	}
	normalizedEmail, err := normalizeEmail(email)
	if err != nil {
		return s.loginFailure(ctx, span, "invalid", validationError("email is invalid"))
	}
	passwordLength := len([]byte(plaintextPassword))
	if passwordLength < 12 || passwordLength > 128 {
		return s.loginFailure(ctx, span, "invalid", validationError("password length is invalid"))
	}
	delay, err := s.limiter.Allow(ctx, auth.LoginAttempt{Email: normalizedEmail, Source: source})
	if err != nil {
		return s.loginFailure(ctx, span, "error", unavailableError(err))
	}
	if delay < 0 {
		return s.loginFailure(ctx, span, "error", unavailableError(errors.New("invalid limiter delay")))
	}
	if delay > 0 {
		return s.loginFailure(ctx, span, "rate_limited", rateLimitedError(delay))
	}

	user, findErr := s.repository.FindLoginUser(ctx, normalizedEmail)
	hash := user.PasswordHash
	if findErr != nil || hash == "" {
		hash = s.dummyHash
	}
	verified, verifyErr := s.hasher.Verify(plaintextPassword, hash)
	if findErr != nil && isContextError(findErr) {
		return s.loginFailure(ctx, span, "error", unavailableError(findErr))
	}
	if findErr != nil && !isMissingLoginUser(findErr) {
		return s.loginFailure(ctx, span, "error", unavailableError(findErr))
	}
	if verifyErr != nil || !verified || findErr != nil || user.Status != "active" {
		if verifyErr != nil {
			return s.loginFailure(ctx, span, "invalid_credentials", invalidCredentialsCauseError(verifyErr))
		}
		if findErr != nil {
			return s.loginFailure(ctx, span, "invalid_credentials", invalidCredentialsCauseError(findErr))
		}
		return s.loginFailure(ctx, span, "invalid_credentials", invalidCredentialsError())
	}

	var upgradedHash *string
	needsRehash, err := s.hasher.NeedsRehash(user.PasswordHash)
	if err != nil {
		return s.loginFailure(ctx, span, "invalid_credentials", invalidCredentialsCauseError(err))
	}
	if needsRehash {
		newHash, hashErr := s.hasher.Hash(plaintextPassword)
		if hashErr != nil {
			return s.loginFailure(ctx, span, "error", unavailableError(hashErr))
		}
		upgradedHash = &newHash
	}
	now := s.clock().UTC().Truncate(time.Second)
	familyID, err := s.nextID()
	if err != nil {
		return s.loginFailure(ctx, span, "error", internalError(err))
	}
	refreshID, err := s.nextID()
	if err != nil {
		return s.loginFailure(ctx, span, "error", internalError(err))
	}
	refreshToken, err := refresh.Generate()
	if err != nil {
		return s.loginFailure(ctx, span, "error", unavailableError(err))
	}
	issued, err := s.tokens.Issue(ctx, user.ID, familyID)
	if err != nil {
		return s.loginFailure(ctx, span, "error", unavailableError(err))
	}
	family := FamilyInput{ID: familyID, ExpiresAt: now.Add(s.config.FamilyTTL), CreatedAt: now}
	refreshInput := RefreshInput{ID: refreshID, Digest: refreshToken.Digest, CreatedAt: now}
	if err := s.repository.CreateLoginSession(ctx, normalizedEmail, user.PasswordHash, upgradedHash, family, refreshInput); err != nil {
		return s.loginFailure(ctx, span, "error", unavailableError(err))
	}
	if err := s.limiter.Success(ctx, auth.LoginAttempt{Email: normalizedEmail, Source: source}); err != nil {
		return s.loginFailure(ctx, span, "error", unavailableError(err))
	}
	s.record(ctx, span, "login", "success", user.ID, familyID)
	return TokenPair{TokenType: "Bearer", AccessToken: issued.Token, AccessExpiresAt: issued.ExpiresAt, RefreshToken: refreshToken.Plaintext, RefreshExpiresAt: family.ExpiresAt}, nil
}

// Refresh rotates a canonical refresh token and issues its replacement access token.
func (s *AuthService) Refresh(ctx context.Context, plaintext string) (TokenPair, error) {
	if ctx == nil {
		return TokenPair{}, validationError("context is required")
	}
	ctx, span := s.startSpan(ctx, "refresh")
	defer span.End()
	if err := ctx.Err(); err != nil {
		s.record(ctx, span, "refresh", "error", "", "")
		return TokenPair{}, unavailableError(err)
	}
	digest, err := refresh.Digest(plaintext)
	if err != nil {
		return s.refreshFailure(ctx, span, "invalid", unauthenticatedError())
	}
	now := s.clock().UTC().Truncate(time.Second)
	childID, err := s.nextID()
	if err != nil {
		return s.refreshFailure(ctx, span, "error", internalError(err))
	}
	child, err := refresh.Generate()
	if err != nil {
		return s.refreshFailure(ctx, span, "error", unavailableError(err))
	}
	var pair TokenPair
	result, rotateErr := s.repository.RotateRefresh(ctx, digest, RefreshInput{ID: childID, Digest: child.Digest, CreatedAt: now}, now, func(userID, familyID string) error {
		issued, issueErr := s.tokens.Issue(ctx, userID, familyID)
		if issueErr != nil {
			return issueErr
		}
		pair = TokenPair{TokenType: "Bearer", AccessToken: issued.Token, AccessExpiresAt: issued.ExpiresAt, RefreshToken: child.Plaintext}
		return nil
	})
	if rotateErr != nil {
		return s.refreshFailure(ctx, span, "error", unavailableError(rotateErr))
	}
	switch result.Outcome {
	case RotationReplay:
		return s.refreshFailureWithIDs(ctx, span, "replay", unauthenticatedError(), result.UserID, result.FamilyID)
	case RotationInvalid:
		return s.refreshFailureWithIDs(ctx, span, "invalid", unauthenticatedError(), result.UserID, result.FamilyID)
	case RotationRotated:
		if pair.AccessToken == "" || pair.RefreshToken == "" || result.FamilyExpiresAt.IsZero() {
			return s.refreshFailure(ctx, span, "error", internalError(errors.New("rotation returned incomplete material")))
		}
		pair.RefreshExpiresAt = result.FamilyExpiresAt
		s.record(ctx, span, "refresh", "success", result.UserID, result.FamilyID)
		return pair, nil
	default:
		return s.refreshFailure(ctx, span, "error", internalError(errors.New("unknown rotation outcome")))
	}
}

// Logout revokes the family associated with a refresh token. Unknown tokens are idempotent.
func (s *AuthService) Logout(ctx context.Context, plaintext string) error {
	if ctx == nil {
		return validationError("context is required")
	}
	ctx, span := s.startSpan(ctx, "logout")
	defer span.End()
	if err := ctx.Err(); err != nil {
		s.record(ctx, span, "logout", "error", "", "")
		return unavailableError(err)
	}
	digest, err := refresh.Digest(plaintext)
	if err != nil {
		s.record(ctx, span, "logout", "success", "", "")
		return nil
	}
	if err := s.repository.RevokeByDigest(ctx, digest, s.clock().UTC().Truncate(time.Second), "logout"); err != nil {
		s.record(ctx, span, "logout", "error", "", "")
		return unavailableError(err)
	}
	s.record(ctx, span, "logout", "success", "", "")
	return nil
}

// LogoutAll revokes every family belonging to the authenticated subject.
func (s *AuthService) LogoutAll(ctx context.Context, subjectID string) error {
	if ctx == nil {
		return validationError("context is required")
	}
	ctx, span := s.startSpan(ctx, "logout_all")
	defer span.End()
	if err := ctx.Err(); err != nil {
		s.record(ctx, span, "logout_all", "error", "", "")
		return unavailableError(err)
	}
	if !canonicalAuthID(subjectID) {
		return s.logoutAllFailure(ctx, span, validationError("subject is required"))
	}
	if err := s.repository.RevokeAll(ctx, subjectID, s.clock().UTC().Truncate(time.Second), "logout_all"); err != nil {
		return s.logoutAllFailure(ctx, span, unavailableError(err))
	}
	s.record(ctx, span, "logout_all", "success", subjectID, "")
	return nil
}

func (s *AuthService) nextID() (string, error) {
	id, err := s.idGenerator()
	if err != nil {
		return "", err
	}
	if !canonicalAuthID(id) {
		return "", errors.New("invalid generated identifier")
	}
	return id, nil
}

func canonicalAuthID(id string) bool {
	parsed, err := uuid.Parse(id)
	return err == nil && parsed.Version() == 7 && parsed.Variant() == uuid.RFC4122 && parsed.String() == id
}

func isMissingLoginUser(err error) bool {
	return err != nil && errors.Is(err, gorm.ErrRecordNotFound)
}

func newUUIDv7() (string, error) {
	id, err := uuid.NewV7()
	if err != nil {
		return "", err
	}
	return id.String(), nil
}

func (s *AuthService) startSpan(ctx context.Context, operation string) (context.Context, trace.Span) {
	return s.tracer.Start(ctx, "identity.auth."+operation, trace.WithAttributes(attribute.String("operation", operation)))
}

func (s *AuthService) record(ctx context.Context, span trace.Span, operation, outcome, userID, familyID string) {
	s.recorder.ObserveAuth(operation, outcome)
	span.SetAttributes(attribute.String("outcome", outcome))
	if userID != "" {
		span.SetAttributes(attribute.String("user_id", userID))
	}
	if familyID != "" {
		span.SetAttributes(attribute.String("family_id", familyID))
	}
	logger := logging.FromContext(ctx, s.logger)
	attrs := []any{"operation", operation, "outcome", outcome}
	if userID != "" {
		attrs = append(attrs, "user_id", userID)
	}
	if familyID != "" {
		attrs = append(attrs, "family_id", familyID)
	}
	logger.Info("authentication", attrs...)
}

func (s *AuthService) loginFailure(ctx context.Context, span trace.Span, outcome string, err error) (TokenPair, error) {
	s.record(ctx, span, "login", outcome, "", "")
	return TokenPair{}, err
}

func (s *AuthService) refreshFailure(ctx context.Context, span trace.Span, outcome string, err error) (TokenPair, error) {
	s.record(ctx, span, "refresh", outcome, "", "")
	return TokenPair{}, err
}

func (s *AuthService) refreshFailureWithIDs(ctx context.Context, span trace.Span, outcome string, err error, userID, familyID string) (TokenPair, error) {
	s.record(ctx, span, "refresh", outcome, userID, familyID)
	return TokenPair{}, err
}

func (s *AuthService) logoutAllFailure(ctx context.Context, span trace.Span, err error) error {
	s.record(ctx, span, "logout_all", "error", "", "")
	return err
}
