package password

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"golang.org/x/crypto/argon2"
)

var (
	errInvalidConfig = errors.New("invalid password hashing configuration")
	errInvalidRandom = errors.New("invalid random source")
	errPHCTooLong    = errors.New("PHC input too long")
)

const maxPHCEncodedLength = 512

// Hasher hashes and verifies passwords using Argon2id.
type Hasher struct {
	config Config
	random io.Reader
}

// New constructs a Hasher after validating its configuration.
func New(config Config, opts ...Option) (*Hasher, error) {
	if err := config.validate(); err != nil {
		return nil, err
	}
	o := options{random: rand.Reader}
	for _, option := range opts {
		if option == nil {
			return nil, errInvalidRandom
		}
		if err := option(&o); err != nil {
			return nil, err
		}
	}
	return &Hasher{config: config, random: o.random}, nil
}

// Hash derives a salted Argon2id key and returns it in PHC format.
func (h *Hasher) Hash(password string) (string, error) {
	salt := make([]byte, h.config.SaltLength)
	if _, err := io.ReadFull(h.random, salt); err != nil {
		return "", errors.New("read random salt")
	}
	key := argon2.IDKey([]byte(password), salt, h.config.Iterations, h.config.Memory, h.config.Parallelism, h.config.KeyLength)
	enc := base64.RawStdEncoding.EncodeToString
	return fmt.Sprintf("$argon2id$v=19$m=%d,t=%d,p=%d$%s$%s", h.config.Memory, h.config.Iterations, h.config.Parallelism, enc(salt), enc(key)), nil
}

// Verify checks a password against a PHC encoded Argon2id hash.
func (h *Hasher) Verify(password, encoded string) (bool, error) {
	p, err := parse(encoded)
	if err != nil {
		return false, fmt.Errorf("invalid password hash: %w", err)
	}
	key := argon2.IDKey([]byte(password), p.salt, p.iterations, p.memory, p.parallelism, uint32(len(p.key)))
	return subtle.ConstantTimeCompare(key, p.key) == 1, nil
}

// NeedsRehash reports whether an encoded hash uses parameters different from the Hasher.
func (h *Hasher) NeedsRehash(encoded string) (bool, error) {
	p, err := parse(encoded)
	if err != nil {
		return false, fmt.Errorf("invalid password hash: %w", err)
	}
	return p.memory != h.config.Memory || p.iterations != h.config.Iterations || p.parallelism != h.config.Parallelism || uint32(len(p.salt)) != h.config.SaltLength || uint32(len(p.key)) != h.config.KeyLength, nil
}

type parsed struct {
	memory, iterations uint32
	parallelism        uint8
	salt, key          []byte
}

func parse(encoded string) (parsed, error) {
	var p parsed
	if len(encoded) > maxPHCEncodedLength {
		return p, errPHCTooLong
	}
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[0] != "" || parts[1] != "argon2id" || parts[2] != "v=19" {
		return p, errors.New("invalid PHC format")
	}
	params := strings.Split(parts[3], ",")
	if len(params) != 3 {
		return p, errors.New("invalid PHC parameters")
	}
	seen := [3]bool{}
	for _, item := range params {
		kv := strings.Split(item, "=")
		if len(kv) != 2 {
			return p, errors.New("invalid PHC parameter")
		}
		var dst *uint32
		switch kv[0] {
		case "m":
			dst = &p.memory
		case "t":
			dst = &p.iterations
		case "p":
			var n uint32
			dst = &n
		default:
			return p, errors.New("invalid PHC parameter")
		}
		idx := map[string]int{"m": 0, "t": 1, "p": 2}[kv[0]]
		if seen[idx] {
			return p, errors.New("duplicate PHC parameter")
		}
		seen[idx] = true
		v, err := parseDecimal(kv[1])
		if err != nil {
			return p, err
		}
		if kv[0] == "p" {
			if v > 255 {
				return p, errors.New("invalid parallelism")
			}
			p.parallelism = uint8(v)
		} else {
			*dst = v
		}
	}
	if !seen[0] || !seen[1] || !seen[2] || p.memory < 8192 || p.memory > 262144 || p.iterations < 1 || p.iterations > 10 || p.parallelism < 1 || p.parallelism > 16 || uint64(p.memory) < uint64(8)*uint64(p.parallelism) {
		return p, errors.New("invalid PHC bounds")
	}
	decode := base64.RawStdEncoding.Strict().DecodeString
	var err error
	if !validEncodedLength(parts[4]) {
		return parsed{}, errors.New("invalid salt")
	}
	p.salt, err = decode(parts[4])
	if err != nil || len(p.salt) < 16 || len(p.salt) > 64 {
		return parsed{}, errors.New("invalid salt")
	}
	if !validEncodedLength(parts[5]) {
		return parsed{}, errors.New("invalid key")
	}
	p.key, err = decode(parts[5])
	if err != nil || len(p.key) < 16 || len(p.key) > 64 {
		return parsed{}, errors.New("invalid key")
	}
	return p, nil
}

func validEncodedLength(s string) bool {
	return len(s) >= base64.RawStdEncoding.EncodedLen(16) && len(s) <= base64.RawStdEncoding.EncodedLen(64) && len(s)%4 != 1
}

func parseDecimal(s string) (uint32, error) {
	if s == "" || (len(s) > 1 && s[0] == '0') {
		return 0, errors.New("invalid decimal parameter")
	}
	v, err := strconv.ParseUint(s, 10, 32)
	if err != nil {
		return 0, errors.New("invalid decimal parameter")
	}
	return uint32(v), nil
}
