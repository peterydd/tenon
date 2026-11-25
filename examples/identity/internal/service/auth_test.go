package service_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/peterydd/tenon/auth"
	"github.com/peterydd/tenon/auth/password"
	"github.com/peterydd/tenon/auth/token"
	"github.com/peterydd/tenon/examples/identity/internal/service"
	"gorm.io/gorm"
)

type authRepoFake struct {
	user         service.LoginUser
	findErr      error
	createErr    error
	rotateErr    error
	rotate       service.RotationResult
	rotateFn     func(func(string, string) error) error
	revokeErr    error
	revokeAllErr error
	created      bool
	logout       bool
	logoutAll    string
}

func (f *authRepoFake) FindLoginUser(context.Context, string) (service.LoginUser, error) {
	return f.user, f.findErr
}
func (f *authRepoFake) CreateLoginSession(context.Context, string, string, *string, service.FamilyInput, service.RefreshInput) error {
	f.created = true
	return f.createErr
}
func (f *authRepoFake) RotateRefresh(_ context.Context, _ [32]byte, _ service.RefreshInput, _ time.Time, prepare func(string, string) error) (service.RotationResult, error) {
	if f.rotateFn != nil {
		if err := f.rotateFn(prepare); err != nil {
			return service.RotationResult{}, err
		}
	}
	return f.rotate, f.rotateErr
}
func (f *authRepoFake) RevokeByDigest(context.Context, [32]byte, time.Time, string) error {
	f.logout = true
	return f.revokeErr
}
func (f *authRepoFake) RevokeAll(_ context.Context, userID string, _ time.Time, _ string) error {
	f.logoutAll = userID
	return f.revokeAllErr
}

type limiterFake struct {
	delay   time.Duration
	err     error
	success int
}

func (f *limiterFake) Allow(context.Context, auth.LoginAttempt) (time.Duration, error) {
	return f.delay, f.err
}
func (f *limiterFake) Success(context.Context, auth.LoginAttempt) error { f.success++; return nil }

type recorderFake struct{ events [][2]string }

func (f *recorderFake) ObserveAuth(operation, outcome string) {
	f.events = append(f.events, [2]string{operation, outcome})
}
func (f *recorderFake) ObserveAuthorization(string) {}

func testManagers(t *testing.T) (*password.Hasher, *token.Manager) {
	t.Helper()
	h, err := password.New(password.Config{Memory: 8192, Iterations: 1, Parallelism: 1, SaltLength: 16, KeyLength: 32})
	if err != nil {
		t.Fatal(err)
	}
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	m, err := token.New(token.Config{Issuer: "test", Audiences: []string{"test"}, ActiveKeyID: "k", PrivateKey: private, PublicKeys: map[string]ed25519.PublicKey{"k": private.Public().(ed25519.PublicKey)}, TTL: 15 * time.Minute}, token.WithClock(func() time.Time { return time.Unix(1700000000, 0).UTC() }))
	if err != nil {
		t.Fatal(err)
	}
	return h, m
}

func TestAuthServiceLoginCreatesSession(t *testing.T) {
	h, tm := testManagers(t)
	hash, err := h.Hash("correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	repo := &authRepoFake{user: service.LoginUser{ID: "019b14d8-0000-7000-8000-000000000010", PasswordHash: hash, Status: "active"}}
	limiter := &limiterFake{}
	serviceUnderTest, err := service.NewAuthService(repo, h, tm, limiter, &recorderFake{}, service.AuthConfig{}, service.WithAuthClock(func() time.Time { return time.Unix(1700000000, 0).UTC() }), service.WithAuthIDGenerator(sequenceIDs("019b14d8-0000-7000-8000-000000000011", "019b14d8-0000-7000-8000-000000000012")))
	if err != nil {
		t.Fatal(err)
	}
	pair, err := serviceUnderTest.Login(context.Background(), " Person@Example.TEST ", "correct horse battery", "cli")
	if err != nil {
		t.Fatal(err)
	}
	if pair.TokenType != "Bearer" || pair.AccessToken == "" || pair.RefreshToken == "" || !repo.created || limiter.success != 1 {
		t.Fatalf("pair=%+v created=%v success=%d", pair, repo.created, limiter.success)
	}
}

func TestAuthServiceInvalidCredentialsAreIndistinguishable(t *testing.T) {
	h, tm := testManagers(t)
	hash, err := h.Hash("correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	newService := func(user service.LoginUser, findErr error) *service.AuthService {
		repo := &authRepoFake{user: user, findErr: findErr}
		s, err := service.NewAuthService(repo, h, tm, &limiterFake{}, &recorderFake{}, service.AuthConfig{}, service.WithAuthIDGenerator(sequenceIDs("019b14d8-0000-7000-8000-000000000011", "019b14d8-0000-7000-8000-000000000012")))
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	base := service.LoginUser{ID: "019b14d8-0000-7000-8000-000000000010", PasswordHash: hash, Status: "active"}
	if _, err := newService(base, nil).Login(context.Background(), "person@example.test", "wrong wrong wrong", "cli"); err == nil {
		t.Fatal("wrong password unexpectedly succeeded")
	}
	if _, err := newService(service.LoginUser{}, gorm.ErrRecordNotFound).Login(context.Background(), "person@example.test", "wrong wrong wrong", "cli"); err == nil {
		t.Fatal("missing user unexpectedly succeeded")
	}
}

func TestAuthServicePreservesInfrastructureCauseWithoutLeakingIt(t *testing.T) {
	h, tm := testManagers(t)
	dbErr := errors.New("database connection secret")
	repo := &authRepoFake{findErr: dbErr}
	s, err := service.NewAuthService(repo, h, tm, &limiterFake{}, &recorderFake{}, service.AuthConfig{})
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.Login(context.Background(), "person@example.test", "correct horse battery", "cli")
	if err == nil || !errors.Is(err, dbErr) {
		t.Fatalf("err=%v errors.Is=%v", err, errors.Is(err, dbErr))
	}
	if strings.Contains(err.Error(), "database connection secret") {
		t.Fatalf("native cause leaked: %v", err)
	}
}

func TestAuthServiceRejectsUnsafeLogoutAllSubject(t *testing.T) {
	h, tm := testManagers(t)
	repo := &authRepoFake{}
	s, err := service.NewAuthService(repo, h, tm, &limiterFake{}, &recorderFake{}, service.AuthConfig{})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.LogoutAll(context.Background(), "person@example.test"); err == nil {
		t.Fatal("unsafe subject unexpectedly accepted")
	}
	if repo.logoutAll != "" {
		t.Fatalf("unsafe subject reached repository: %q", repo.logoutAll)
	}
}

func TestAuthServiceRejectsNegativeLimiterDelay(t *testing.T) {
	h, tm := testManagers(t)
	repo := &authRepoFake{}
	s, err := service.NewAuthService(repo, h, tm, &limiterFake{delay: -time.Second}, &recorderFake{}, service.AuthConfig{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Login(context.Background(), "person@example.test", "correct horse battery", "cli"); err == nil {
		t.Fatal("negative limiter delay unexpectedly allowed")
	}
	if repo.created {
		t.Fatal("session created after limiter failure")
	}
}

func TestAuthServiceObservesCanceledLogin(t *testing.T) {
	h, tm := testManagers(t)
	recorder := &recorderFake{}
	s, err := service.NewAuthService(&authRepoFake{}, h, tm, &limiterFake{}, recorder, service.AuthConfig{})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := s.Login(ctx, "person@example.test", "correct horse battery", "cli"); err == nil {
		t.Fatal("canceled login unexpectedly succeeded")
	}
	if len(recorder.events) != 1 || recorder.events[0] != [2]string{"login", "error"} {
		t.Fatalf("events=%v", recorder.events)
	}
}

func TestAuthServiceRefreshPrepareFailureReturnsNoMaterial(t *testing.T) {
	h, tm := testManagers(t)
	repo := &authRepoFake{rotateErr: errors.New("rollback"), rotate: service.RotationResult{Outcome: service.RotationRotated, UserID: "019b14d8-0000-7000-8000-000000000010", FamilyID: "019b14d8-0000-7000-8000-000000000011", FamilyExpiresAt: time.Unix(1700000000, 0).Add(24 * time.Hour)}, rotateFn: func(prepare func(string, string) error) error {
		return prepare("019b14d8-0000-7000-8000-000000000010", "019b14d8-0000-7000-8000-000000000011")
	}}
	s, err := service.NewAuthService(repo, h, tm, &limiterFake{}, &recorderFake{}, service.AuthConfig{}, service.WithAuthIDGenerator(sequenceIDs("019b14d8-0000-7000-8000-000000000012")))
	if err != nil {
		t.Fatal(err)
	}
	pair, err := s.Refresh(context.Background(), "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA")
	if err == nil || pair.AccessToken != "" || pair.RefreshToken != "" {
		t.Fatalf("pair=%+v err=%v", pair, err)
	}
}

func TestAuthServiceLogoutIsIdempotent(t *testing.T) {
	h, tm := testManagers(t)
	repo := &authRepoFake{}
	s, err := service.NewAuthService(repo, h, tm, &limiterFake{}, &recorderFake{}, service.AuthConfig{})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Logout(context.Background(), "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"); err != nil {
		t.Fatal(err)
	}
	if !repo.logout {
		t.Fatal("repository was not called")
	}
	if err := s.LogoutAll(context.Background(), "019b14d8-0000-7000-8000-000000000010"); err != nil {
		t.Fatal(err)
	}
	if repo.logoutAll != "019b14d8-0000-7000-8000-000000000010" {
		t.Fatalf("logout all subject=%q", repo.logoutAll)
	}
}

func sequenceIDs(ids ...string) func() (string, error) {
	index := 0
	return func() (string, error) {
		if index >= len(ids) {
			return "019b14d8-0000-7000-8000-000000000099", nil
		}
		id := ids[index]
		index++
		return id, nil
	}
}
