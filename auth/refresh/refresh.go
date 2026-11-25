// Package refresh provides high-entropy refresh token generation and hashing.
package refresh

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"io"
)

const tokenSize = 32

var (
	errInvalidOption = errors.New("refresh: invalid option")
	errRandomRead    = errors.New("refresh: unable to read random bytes")
	errInvalidToken  = errors.New("refresh: invalid token")
)

// Token contains the client-facing plaintext token and its SHA-256 digest.
// Store Digest rather than Plaintext when persisting refresh-token state.
type Token struct {
	// Plaintext is the 43-character token returned to the client.
	Plaintext string
	// Digest is the SHA-256 hash of the token's decoded 32-byte value.
	Digest [32]byte
}

type options struct {
	random io.Reader
}

// Option configures token generation.
type Option func(*options) error

// WithRandom configures the entropy source used to generate a token.
// Passing a nil reader causes Generate to return an error.
func WithRandom(reader io.Reader) Option {
	return func(config *options) error {
		if reader == nil {
			return errInvalidOption
		}
		config.random = reader
		return nil
	}
}

// Generate creates a token using 32 bytes from crypto/rand.Reader by default.
// The plaintext is encoded as 43 unpadded Base64URL characters, and Digest
// contains the SHA-256 hash of the decoded random bytes.
func Generate(opts ...Option) (Token, error) {
	config := options{random: rand.Reader}
	for _, opt := range opts {
		if opt == nil || opt(&config) != nil {
			return Token{}, errInvalidOption
		}
	}
	if config.random == nil {
		return Token{}, errInvalidOption
	}

	var raw [tokenSize]byte
	if _, err := io.ReadFull(config.random, raw[:]); err != nil {
		return Token{}, errRandomRead
	}

	return Token{
		Plaintext: base64.RawURLEncoding.EncodeToString(raw[:]),
		Digest:    sha256.Sum256(raw[:]),
	}, nil
}

// Digest validates a canonical unpadded Base64URL refresh token and returns
// the SHA-256 hash of its 32 decoded bytes. Errors never include the input.
func Digest(plaintext string) ([32]byte, error) {
	if len(plaintext) != 43 {
		return [32]byte{}, errInvalidToken
	}
	decoded, err := base64.RawURLEncoding.Strict().DecodeString(plaintext)
	if err != nil || len(decoded) != tokenSize || base64.RawURLEncoding.EncodeToString(decoded) != plaintext {
		return [32]byte{}, errInvalidToken
	}
	return sha256.Sum256(decoded), nil
}
