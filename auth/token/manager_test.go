package token

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/peterydd/tenon/auth"
)

const (
	testUserID   = "019ab6a5-0000-7000-8000-000000000001"
	testFamilyID = "019ab6a5-0000-7000-8000-000000000002"
	testTokenID  = "019ab6a5-0000-7000-8000-000000000003"
)

var testNow = time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)

func keys(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return pub, priv
}

func config(pub ed25519.PublicKey, priv ed25519.PrivateKey) Config {
	return Config{Issuer: "tenon", Audiences: []string{"tenon-api"}, ActiveKeyID: "new", PrivateKey: priv, PublicKeys: map[string]ed25519.PublicKey{"new": pub}}
}

func manager(t *testing.T) (*Manager, ed25519.PrivateKey) {
	t.Helper()
	pub, priv := keys(t)
	m, err := New(config(pub, priv), WithClock(func() time.Time { return testNow }))
	if err != nil {
		t.Fatal(err)
	}
	return m, priv
}

func claims() jwt.MapClaims {
	return jwt.MapClaims{"iss": "tenon", "aud": []string{"tenon-api"}, "sub": testUserID, "sid": testFamilyID, "jti": testTokenID, "iat": testNow.Unix(), "nbf": testNow.Unix(), "exp": testNow.Add(15 * time.Minute).Unix()}
}

func signed(t *testing.T, method jwt.SigningMethod, key any, kid string, c jwt.MapClaims) string {
	t.Helper()
	tok := jwt.NewWithClaims(method, c)
	tok.Header["kid"] = kid
	s, err := tok.SignedString(key)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestIssueAndVerifyMinimalClaims(t *testing.T) {
	m, _ := manager(t)
	var verifier auth.AccessVerifier = m
	issued, err := m.Issue(context.Background(), testUserID, testFamilyID)
	if err != nil {
		t.Fatal(err)
	}
	c, err := verifier.Verify(context.Background(), issued.Token)
	if err != nil {
		t.Fatal(err)
	}
	if c.SubjectID() != testUserID || c.SessionID() != testFamilyID || c.TokenID() == "" || issued.IssuedAt != testNow || issued.ExpiresAt != testNow.Add(15*time.Minute) || !c.IssuedAt().Equal(testNow) || !c.ExpiresAt().Equal(issued.ExpiresAt) {
		t.Fatalf("issued=%+v credential=%+v", issued, c)
	}
	parsed, _, err := jwt.NewParser().ParseUnverified(issued.Token, jwt.MapClaims{})
	if err != nil {
		t.Fatal(err)
	}
	got := parsed.Claims.(jwt.MapClaims)
	if parsed.Header["alg"] != "EdDSA" || parsed.Header["kid"] != "new" || len(got) != 8 || got["iat"] != float64(testNow.Unix()) || got["nbf"] != float64(testNow.Unix()) || got["exp"] != float64(testNow.Add(15*time.Minute).Unix()) {
		t.Fatalf("unexpected header or claims: %v %v", parsed.Header, got)
	}
	for _, name := range []string{"email", "roles", "permissions"} {
		if _, ok := got[name]; ok {
			t.Fatalf("claim %s leaked", name)
		}
	}
}

func TestRotation(t *testing.T) {
	oldPub, oldPriv := keys(t)
	newPub, newPriv := keys(t)
	cfg := config(newPub, newPriv)
	cfg.PublicKeys["old"] = oldPub
	m, err := New(cfg, WithClock(func() time.Time { return testNow }))
	if err != nil {
		t.Fatal(err)
	}
	oldToken := signed(t, jwt.SigningMethodEdDSA, oldPriv, "old", claims())
	if _, err := m.Verify(context.Background(), oldToken); err != nil {
		t.Fatal(err)
	}
	issued, err := m.Issue(context.Background(), testUserID, testFamilyID)
	if err != nil {
		t.Fatal(err)
	}
	parsed, _, _ := jwt.NewParser().ParseUnverified(issued.Token, jwt.MapClaims{})
	if parsed.Header["kid"] != "new" {
		t.Fatalf("kid=%v", parsed.Header["kid"])
	}
	delete(cfg.PublicKeys, "old")
	if _, err := m.Verify(context.Background(), oldToken); err != nil {
		t.Fatalf("manager lost its copied old key: %v", err)
	}
	withoutOld := config(newPub, newPriv)
	m2, err := New(withoutOld, WithClock(func() time.Time { return testNow }))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m2.Verify(context.Background(), oldToken); err == nil {
		t.Fatal("removed key accepted")
	}
	if _, err := m2.Verify(context.Background(), issued.Token); err != nil {
		t.Fatal(err)
	}
}

func TestVerifyRejectsMalformedClaims(t *testing.T) {
	m, priv := manager(t)
	cases := map[string]func(jwt.MapClaims){
		"missing issuer":     func(c jwt.MapClaims) { delete(c, "iss") },
		"missing audience":   func(c jwt.MapClaims) { delete(c, "aud") },
		"missing subject":    func(c jwt.MapClaims) { delete(c, "sub") },
		"missing session":    func(c jwt.MapClaims) { delete(c, "sid") },
		"missing token id":   func(c jwt.MapClaims) { delete(c, "jti") },
		"missing issued at":  func(c jwt.MapClaims) { delete(c, "iat") },
		"missing not before": func(c jwt.MapClaims) { delete(c, "nbf") },
		"missing expiry":     func(c jwt.MapClaims) { delete(c, "exp") },
		"issuer":             func(c jwt.MapClaims) { c["iss"] = "other" },
		"audience":           func(c jwt.MapClaims) { c["aud"] = []string{"other"} },
		"expired":            func(c jwt.MapClaims) { c["exp"] = testNow.Add(-time.Minute).Unix() },
		"not yet valid":      func(c jwt.MapClaims) { c["nbf"] = testNow.Add(time.Minute).Unix() },
		"iat after nbf":      func(c jwt.MapClaims) { c["nbf"] = testNow.Add(-time.Minute).Unix() },
		"nbf after exp": func(c jwt.MapClaims) {
			c["nbf"] = testNow.Add(5 * time.Second).Unix()
			c["exp"] = testNow.Add(time.Second).Unix()
		},
		"noncanonical subject":  func(c jwt.MapClaims) { c["sub"] = strings.ToUpper(testUserID) },
		"wrong version session": func(c jwt.MapClaims) { c["sid"] = "019ab6a5-0000-4000-8000-000000000002" },
		"wrong variant session": func(c jwt.MapClaims) { c["sid"] = "019ab6a5-0000-7000-0000-000000000002" },
		"noncanonical jti":      func(c jwt.MapClaims) { c["jti"] = strings.ToUpper(testTokenID) },
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			c := claims()
			change(c)
			if _, err := m.Verify(context.Background(), signed(t, jwt.SigningMethodEdDSA, priv, "new", c)); err == nil {
				t.Fatal("accepted malformed claim")
			}
		})
	}
}

func TestVerifyRejectsHeaderAndSignatureAttacks(t *testing.T) {
	m, priv := manager(t)
	_, otherPriv := keys(t)
	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	cases := map[string]string{
		"unknown kid": signed(t, jwt.SigningMethodEdDSA, priv, "unknown", claims()),
		"empty kid":   signed(t, jwt.SigningMethodEdDSA, priv, "", claims()),
		"wrong key":   signed(t, jwt.SigningMethodEdDSA, otherPriv, "new", claims()),
		"none":        signed(t, jwt.SigningMethodNone, jwt.UnsafeAllowNoneSignatureType, "new", claims()),
		"HS256":       signed(t, jwt.SigningMethodHS256, []byte(priv), "new", claims()),
		"RS256":       signed(t, jwt.SigningMethodRS256, rsaKey, "new", claims()),
	}
	for name, raw := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := m.Verify(context.Background(), raw); err == nil {
				t.Fatal("accepted attack")
			}
		})
	}
}

func TestBoundsContextsAndSafeErrors(t *testing.T) {
	m, _ := manager(t)
	for _, id := range []string{"secret credential", strings.ToUpper(testUserID), "019ab6a5-0000-4000-8000-000000000001"} {
		_, err := m.Issue(context.Background(), id, testFamilyID)
		if err == nil || strings.Contains(err.Error(), id) {
			t.Fatalf("issue error leaks %q: %v", id, err)
		}
		if errors.Unwrap(err) == nil {
			t.Fatal("issue cause lost")
		}
	}
	for _, raw := range []string{"secret credential", strings.Repeat("x", 8193)} {
		_, err := m.Verify(context.Background(), raw)
		if err == nil || strings.Contains(err.Error(), raw) {
			t.Fatalf("verify error leaks token: %v", err)
		}
		if errors.Unwrap(err) == nil {
			t.Fatal("verify cause lost")
		}
	}
	if _, err := m.Issue(nil, testUserID, testFamilyID); err == nil {
		t.Fatal("nil issue context")
	}
	if _, err := m.Verify(nil, "a.b.c"); err == nil {
		t.Fatal("nil verify context")
	}
}

func TestConfigValidationAndKeyCopy(t *testing.T) {
	pub, priv := keys(t)
	for name, mutate := range map[string]func(*Config){
		"ttl below":          func(c *Config) { c.TTL = time.Minute - time.Nanosecond },
		"ttl above":          func(c *Config) { c.TTL = time.Hour + time.Nanosecond },
		"leeway above":       func(c *Config) { c.Leeway = 5*time.Minute + time.Nanosecond },
		"negative leeway":    func(c *Config) { c.Leeway = -time.Nanosecond },
		"empty issuer":       func(c *Config) { c.Issuer = "" },
		"control issuer":     func(c *Config) { c.Issuer = "bad\nissuer" },
		"long audience":      func(c *Config) { c.Audiences = []string{strings.Repeat("a", 257)} },
		"duplicate audience": func(c *Config) { c.Audiences = []string{"x", "x"} },
		"too many audiences": func(c *Config) {
			for i := 0; i < 17; i++ {
				c.Audiences = append(c.Audiences, string(rune('A'+i)))
			}
		},
		"invalid kid":         func(c *Config) { c.ActiveKeyID = "bad kid" },
		"wrong active public": func(c *Config) { other, _ := keys(t); c.PublicKeys["new"] = other },
		"short private key":   func(c *Config) { c.PrivateKey = ed25519.PrivateKey{1} },
		"inconsistent private key": func(c *Config) {
			c.PrivateKey = append(ed25519.PrivateKey(nil), c.PrivateKey...)
			c.PrivateKey[0] ^= 0xff
		},
	} {
		t.Run(name, func(t *testing.T) {
			c := config(pub, priv)
			mutate(&c)
			if _, err := New(c); err == nil {
				t.Fatal("accepted invalid config")
			}
		})
	}
	cfg := config(pub, priv)
	m, err := New(cfg, WithClock(func() time.Time { return testNow }))
	if err != nil {
		t.Fatal(err)
	}
	for i := range priv {
		priv[i] = 0
	}
	for i := range pub {
		pub[i] = 0
	}
	delete(cfg.PublicKeys, "new")
	cfg.Audiences[0] = "other"
	issued, err := m.Issue(context.Background(), testUserID, testFamilyID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Verify(context.Background(), issued.Token); err != nil {
		t.Fatal(err)
	}
}

func TestClockAndLeeway(t *testing.T) {
	pub, priv := keys(t)
	cfg := config(pub, priv)
	cfg.TTL = time.Minute
	cfg.Leeway = time.Minute
	m, err := New(cfg, WithClock(func() time.Time { return testNow.Add(20 * time.Second) }))
	if err != nil {
		t.Fatal(err)
	}
	c := claims()
	c["iat"] = testNow.Add(-2 * time.Minute).Unix()
	c["nbf"] = testNow.Add(-time.Minute).Unix()
	c["exp"] = testNow.Add(-30 * time.Second).Unix()
	if _, err := m.Verify(context.Background(), signed(t, jwt.SigningMethodEdDSA, priv, "new", c)); err != nil {
		t.Fatal(err)
	}
	c["exp"] = testNow.Add(-2 * time.Minute).Unix()
	c["iat"] = testNow.Add(-4 * time.Minute).Unix()
	c["nbf"] = testNow.Add(-3 * time.Minute).Unix()
	if _, err := m.Verify(context.Background(), signed(t, jwt.SigningMethodEdDSA, priv, "new", c)); err == nil {
		t.Fatal("accepted beyond leeway")
	}
}

func TestIssuedExpiryMatchesSignedExpiry(t *testing.T) {
	pub, priv := keys(t)
	cfg := config(pub, priv)
	cfg.TTL = time.Minute + 500*time.Millisecond
	m, err := New(cfg, WithClock(func() time.Time { return testNow }))
	if err != nil {
		t.Fatal(err)
	}
	issued, err := m.Issue(context.Background(), testUserID, testFamilyID)
	if err != nil {
		t.Fatal(err)
	}
	credential, err := m.Verify(context.Background(), issued.Token)
	if err != nil {
		t.Fatal(err)
	}
	if !issued.ExpiresAt.Equal(credential.ExpiresAt()) {
		t.Fatalf("metadata expiry %v, token expiry %v", issued.ExpiresAt, credential.ExpiresAt())
	}
}
