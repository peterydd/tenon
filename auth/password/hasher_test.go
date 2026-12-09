package password_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/peterydd/tenon/auth/password"
)

func TestHashVerifyAndNeedsRehash(t *testing.T) {
	current, err := password.New(password.Config{Memory: 8192, Iterations: 1, Parallelism: 1, SaltLength: 16, KeyLength: 32})
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := current.Hash(" exact password ")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(encoded, "$argon2id$v=19$m=8192,t=1,p=1$") {
		t.Fatalf("PHC prefix = %q", encoded)
	}
	if ok, err := current.Verify(" exact password ", encoded); err != nil || !ok {
		t.Fatalf("verify=%v err=%v", ok, err)
	}
	if ok, err := current.Verify("exact password", encoded); err != nil || ok {
		t.Fatalf("password was normalized: ok=%v err=%v", ok, err)
	}
	stronger, err := password.New(password.Config{Memory: 8192, Iterations: 2, Parallelism: 1, SaltLength: 16, KeyLength: 32})
	if err != nil {
		t.Fatal(err)
	}
	if needs, err := stronger.NeedsRehash(encoded); err != nil || !needs {
		t.Fatalf("needs=%v err=%v", needs, err)
	}
	if needs, err := current.NeedsRehash(encoded); err != nil || needs {
		t.Fatalf("needs=%v err=%v", needs, err)
	}
}

func TestHashUsesUniqueSalts(t *testing.T) {
	h, err := password.New(password.Config{Memory: 8192, Iterations: 1, Parallelism: 1, SaltLength: 16, KeyLength: 16})
	if err != nil {
		t.Fatal(err)
	}
	a, err := h.Hash("same")
	if err != nil {
		t.Fatal(err)
	}
	b, err := h.Hash("same")
	if err != nil {
		t.Fatal(err)
	}
	if a == b {
		t.Fatal("hashes reused salt")
	}
}

type failingReader struct{}

func (failingReader) Read([]byte) (int, error) { return 0, errors.New("entropy unavailable") }

func TestHashEntropyFailure(t *testing.T) {
	h, err := password.New(password.Config{Memory: 8192, Iterations: 1, Parallelism: 1, SaltLength: 16, KeyLength: 16}, password.WithRandom(failingReader{}))
	if err != nil {
		t.Fatal(err)
	}
	got, hashErr := h.Hash("secret")
	if hashErr == nil || !strings.Contains(hashErr.Error(), "random") {
		t.Fatalf("err=%v", hashErr)
	}
	if strings.Contains(hashErr.Error(), "secret") || got != "" {
		t.Fatal("error leaked password")
	}
}

func TestMalformedHashes(t *testing.T) {
	h, err := password.New(password.Config{Memory: 8192, Iterations: 1, Parallelism: 1, SaltLength: 16, KeyLength: 16})
	if err != nil {
		t.Fatal(err)
	}
	valid, err := h.Hash("secret")
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(valid, "$")
	cases := []string{
		valid + "$extra",
		strings.Replace(valid, "$argon2id$", "$argon2i$", 1),
		strings.Replace(valid, "v=19", "v=16", 1),
		strings.Replace(valid, "$", "_", 1),
		strings.Replace(valid, parts[len(parts)-2], "%%%", 1),
	}
	for _, encoded := range cases {
		t.Run(encoded, func(t *testing.T) {
			if ok, err := h.Verify("secret", encoded); err == nil || ok {
				t.Fatalf("ok=%v err=%v", ok, err)
			}
			if _, err := h.NeedsRehash(encoded); err == nil {
				t.Fatal("malformed hash accepted")
			}
		})
	}
}

func TestRejectsOversizedEncodedFieldsBeforeDecode(t *testing.T) {
	h, err := password.New(password.Config{Memory: 8192, Iterations: 1, Parallelism: 1, SaltLength: 16, KeyLength: 16})
	if err != nil {
		t.Fatal(err)
	}
	oversized := "$argon2id$v=19$m=8192,t=1,p=1$" + strings.Repeat("A", 87) + "$" + strings.Repeat("A", 87)
	if ok, err := h.Verify("secret", oversized); err == nil || ok {
		t.Fatalf("ok=%v err=%v", ok, err)
	}
	if _, err := h.NeedsRehash(oversized); err == nil {
		t.Fatal("oversized fields accepted")
	}
}

func TestRejectsOversizedPHCInputBeforeParsing(t *testing.T) {
	h, err := password.New(password.Config{Memory: 8192, Iterations: 1, Parallelism: 1, SaltLength: 16, KeyLength: 16})
	if err != nil {
		t.Fatal(err)
	}
	encoded := strings.Repeat("$", 1<<20)
	if ok, err := h.Verify("secret", encoded); err == nil || ok || !strings.Contains(err.Error(), "PHC input too long") {
		t.Fatalf("ok=%v err=%v", ok, err)
	}
	if _, err := h.NeedsRehash(encoded); err == nil || !strings.Contains(err.Error(), "PHC input too long") {
		t.Fatalf("oversized PHC input error = %v", err)
	}
}

func TestDefaultConfig(t *testing.T) {
	if got := password.DefaultConfig(); got != (password.Config{Memory: 65536, Iterations: 3, Parallelism: 2, SaltLength: 16, KeyLength: 32}) {
		t.Fatalf("config=%+v", got)
	}
}

func TestConfigBounds(t *testing.T) {
	base := password.Config{Memory: 8192, Iterations: 1, Parallelism: 1, SaltLength: 16, KeyLength: 16}
	cases := []struct {
		name   string
		mutate func(*password.Config)
	}{
		{"memory-low", func(c *password.Config) { c.Memory = 8191 }}, {"memory-high", func(c *password.Config) { c.Memory = 262145 }},
		{"iterations-low", func(c *password.Config) { c.Iterations = 0 }}, {"iterations-high", func(c *password.Config) { c.Iterations = 11 }},
		{"parallelism-low", func(c *password.Config) { c.Parallelism = 0 }}, {"parallelism-high", func(c *password.Config) { c.Parallelism = 17 }},
		{"salt-low", func(c *password.Config) { c.SaltLength = 15 }}, {"salt-high", func(c *password.Config) { c.SaltLength = 65 }},
		{"key-low", func(c *password.Config) { c.KeyLength = 15 }}, {"key-high", func(c *password.Config) { c.KeyLength = 65 }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := base
			tc.mutate(&c)
			if _, err := password.New(c); err == nil {
				t.Fatal("invalid config accepted")
			}
		})
	}
}
