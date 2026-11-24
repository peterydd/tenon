package auth_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/peterydd/tenon/auth"
)

func TestIdentityCopiesSortsAndMatchesPermissions(t *testing.T) {
	input := []string{"users.write", "users.read", "users.read"}
	identity, err := auth.NewIdentity("019b14d8-0000-7000-8000-000000000010", "019b14d8-0000-7000-8000-000000000011", input)
	if err != nil {
		t.Fatal(err)
	}
	input[0] = "changed"
	if identity.SubjectID() != "019b14d8-0000-7000-8000-000000000010" || identity.SessionID() != "019b14d8-0000-7000-8000-000000000011" {
		t.Fatal("identity identifiers changed")
	}
	if !identity.HasPermission("users.read") || !identity.HasPermission("users.write") || identity.HasPermission("users") || identity.HasPermission("USERS.READ") {
		t.Fatalf("permission set changed or matched inexactly: %v", identity.Permissions())
	}
	got := identity.Permissions()
	if len(got) != 2 || got[0] != "users.read" || got[1] != "users.write" {
		t.Fatalf("permissions not sorted and unique: %v", got)
	}
	got[0] = "changed-again"
	if identity.HasPermission("changed-again") || !identity.HasPermission("users.read") {
		t.Fatal("Permissions exposed mutable storage")
	}
}

func TestIdentityRejectsInvalidInput(t *testing.T) {
	for _, tc := range []struct {
		name, subject, session string
		permissions            []string
	}{
		{"empty subject", "", "session", nil},
		{"empty session", "subject", "", nil},
		{"empty permission", "subject", "session", []string{""}},
		{"no dot", "subject", "session", []string{"users"}},
		{"empty segment", "subject", "session", []string{"users..read"}},
		{"leading dot", "subject", "session", []string{".read"}},
		{"trailing dot", "subject", "session", []string{"users."}},
		{"uppercase", "subject", "session", []string{"Users.read"}},
		{"hyphen", "subject", "session", []string{"users.read-all"}},
		{"non ASCII", "subject", "session", []string{"users.réad"}},
		{"too long", "subject", "session", []string{"a." + strings.Repeat("b", 127)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := auth.NewIdentity(tc.subject, tc.session, tc.permissions); err == nil {
				t.Fatal("NewIdentity accepted invalid input")
			}
		})
	}
	if _, err := auth.NewIdentity("subject", "session", []string{"a." + strings.Repeat("b", 126)}); err != nil {
		t.Fatalf("NewIdentity rejected 128-byte permission: %v", err)
	}
}

func TestIdentityContextIsExplicitAndIndependent(t *testing.T) {
	first, _ := auth.NewIdentity("first", "session-1", []string{"users.read"})
	second, _ := auth.NewIdentity("second", "session-2", nil)
	base := context.Background()
	if _, ok := auth.IdentityFromContext(base); ok {
		t.Fatal("empty context contained identity")
	}
	firstContext := auth.WithIdentity(base, first)
	secondContext := auth.WithIdentity(base, second)
	for _, tc := range []struct {
		ctx  context.Context
		want *auth.Identity
	}{
		{firstContext, first},
		{secondContext, second},
		{auth.WithIdentity(firstContext, second), second},
	} {
		if got, ok := auth.IdentityFromContext(tc.ctx); !ok || got != tc.want {
			t.Fatalf("identity=%v ok=%v, want %v", got, ok, tc.want)
		}
	}
	if got, _ := auth.IdentityFromContext(firstContext); got != first {
		t.Fatal("derived context changed its parent")
	}
}

func TestIdentityContextRejectsNil(t *testing.T) {
	identity, _ := auth.NewIdentity("subject", "session", nil)
	for _, tc := range []struct {
		name string
		call func()
	}{
		{"nil context in WithIdentity", func() { auth.WithIdentity(nil, identity) }},
		{"nil identity in WithIdentity", func() { auth.WithIdentity(context.Background(), nil) }},
		{"nil context in IdentityFromContext", func() { auth.IdentityFromContext(nil) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Fatal("accepted nil input")
				}
			}()
			tc.call()
		})
	}
}

func TestCredentialRejectsInvalidValidity(t *testing.T) {
	issued := time.Date(2026, 11, 24, 0, 0, 0, 0, time.UTC)
	expires := issued.Add(time.Hour)
	for _, tc := range []struct {
		name, subject, session, token string
		issued, expires               time.Time
	}{
		{"empty subject", "", "session", "token", issued, expires},
		{"empty session", "subject", "", "token", issued, expires},
		{"empty token", "subject", "session", "", issued, expires},
		{"zero issued", "subject", "session", "token", time.Time{}, expires},
		{"zero expires", "subject", "session", "token", issued, time.Time{}},
		{"equal timestamps", "subject", "session", "token", issued, issued},
		{"reversed timestamps", "subject", "session", "token", expires, issued},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := auth.NewCredential(tc.subject, tc.session, tc.token, tc.issued, tc.expires); err == nil {
				t.Fatal("NewCredential accepted invalid validity")
			}
		})
	}
	credential, err := auth.NewCredential("subject", "session", "token", issued, expires)
	if err != nil {
		t.Fatal(err)
	}
	if credential.SubjectID() != "subject" || credential.SessionID() != "session" || credential.TokenID() != "token" || !credential.IssuedAt().Equal(issued) || !credential.ExpiresAt().Equal(expires) {
		t.Fatalf("credential fields changed: %+v", credential)
	}
}

type verifierFake struct{}

func (verifierFake) Verify(context.Context, string) (auth.Credential, error) {
	return auth.Credential{}, nil
}

type resolverFake struct{}

func (resolverFake) Resolve(context.Context, string, string) (*auth.Identity, error) {
	return nil, nil
}

type limiterFake struct{}

func (limiterFake) Allow(context.Context, auth.LoginAttempt) (time.Duration, error) {
	return 0, nil
}

func (limiterFake) Success(context.Context, auth.LoginAttempt) error { return nil }

var (
	_ auth.AccessVerifier   = verifierFake{}
	_ auth.IdentityResolver = resolverFake{}
	_ auth.AttemptLimiter   = limiterFake{}
	_ auth.Recorder         = auth.NopRecorder{}
	_ auth.AccessVerifier   = (*verifierFake)(nil)
	_ auth.IdentityResolver = (*resolverFake)(nil)
	_ auth.AttemptLimiter   = (*limiterFake)(nil)
)

func TestNopRecorderAcceptsObservations(t *testing.T) {
	var recorder auth.Recorder = auth.NopRecorder{}
	recorder.ObserveAuth("verify", "success")
	recorder.ObserveAuthorization("denied")
	attempt := auth.LoginAttempt{Email: "user@example.com", Source: "127.0.0.1"}
	if attempt.Email != "user@example.com" || attempt.Source != "127.0.0.1" {
		t.Fatal("login attempt fields changed")
	}
}
