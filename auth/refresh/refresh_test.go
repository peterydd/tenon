package refresh_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/peterydd/tenon/auth/refresh"
)

func TestGenerateEncodes32RandomBytes(t *testing.T) {
	plain := bytes.Repeat([]byte{0}, 32)
	got, err := refresh.Generate(refresh.WithRandom(bytes.NewReader(plain)))
	if err != nil {
		t.Fatal(err)
	}
	if got.Plaintext != "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA" {
		t.Fatalf("unexpected token encoding: %q", got.Plaintext)
	}
	if len(got.Plaintext) != 43 || strings.Contains(got.Plaintext, "=") {
		t.Fatalf("token is not 43 unpadded characters: %q", got.Plaintext)
	}
	wantDigest := sha256.Sum256(plain)
	if got.Digest != wantDigest {
		t.Fatalf("digest = %x, want %x", got.Digest, wantDigest)
	}
}

func TestGenerateUsesIndependentRandomBytes(t *testing.T) {
	first, err := refresh.Generate()
	if err != nil {
		t.Fatal(err)
	}
	second, err := refresh.Generate()
	if err != nil {
		t.Fatal(err)
	}
	if first.Plaintext == second.Plaintext {
		t.Fatal("independent generated tokens matched")
	}
}

func TestDigestCanonicalToken(t *testing.T) {
	plain := make([]byte, 32)
	for i := range plain {
		plain[i] = byte(i)
	}
	encoded := "AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8"
	got, err := refresh.Digest(encoded)
	if err != nil {
		t.Fatal(err)
	}
	want := sha256.Sum256(plain)
	if got != want {
		t.Fatalf("digest = %x, want %x", got, want)
	}
}

func TestDigestRejectsMalformedTokensWithoutEchoingInput(t *testing.T) {
	valid := base64.RawURLEncoding.EncodeToString(make([]byte, 32))
	tests := []struct {
		name  string
		input string
	}{
		{name: "empty", input: ""},
		{name: "padded", input: valid + "="},
		{name: "invalid alphabet", input: strings.Repeat("!", 43)},
		{name: "short", input: valid[:42]},
		{name: "long", input: valid + "A"},
		{name: "noncanonical", input: valid[:42] + "B"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := refresh.Digest(test.input)
			if err == nil {
				t.Fatal("Digest accepted malformed token")
			}
			if test.input != "" && strings.Contains(err.Error(), test.input) {
				t.Fatal("error exposed token input")
			}
		})
	}
}

func TestGenerateReadFailureIsOpaque(t *testing.T) {
	secret := "private-entropy-error"
	_, err := refresh.Generate(refresh.WithRandom(errorReader{err: errors.New(secret)}))
	if err == nil {
		t.Fatal("Generate accepted failed entropy source")
	}
	if strings.Contains(err.Error(), secret) {
		t.Fatal("error exposed entropy reader details")
	}
}

func TestGenerateRejectsNilRandomReader(t *testing.T) {
	_, err := refresh.Generate(refresh.WithRandom(nil))
	if err == nil {
		t.Fatal("Generate accepted nil entropy source")
	}
}

func TestGenerateRequiresFullEntropyBuffer(t *testing.T) {
	_, err := refresh.Generate(refresh.WithRandom(shortReader{}))
	if err == nil {
		t.Fatal("Generate accepted short entropy source")
	}
}

type errorReader struct{ err error }

func (r errorReader) Read([]byte) (int, error) { return 0, r.err }

type shortReader struct{}

func (shortReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	p[0] = 1
	return 1, io.EOF
}
