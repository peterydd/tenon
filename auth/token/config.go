package token

import (
	"bytes"
	"crypto/ed25519"
	"errors"
	"time"
)

// Config supplies the signing key and trusted verification keys.
type Config struct {
	Issuer      string
	Audiences   []string
	ActiveKeyID string
	PrivateKey  ed25519.PrivateKey
	PublicKeys  map[string]ed25519.PublicKey
	TTL         time.Duration
	Leeway      time.Duration
}

func (c *Config) normalizeAndValidate() error {
	if c.TTL == 0 {
		c.TTL = 15 * time.Minute
	}
	if c.Leeway == 0 {
		c.Leeway = 30 * time.Second
	}
	if c.TTL < time.Minute || c.TTL > time.Hour || c.Leeway < 0 || c.Leeway > 5*time.Minute {
		return errors.New("invalid token validity settings")
	}
	if !validText(c.Issuer) || len(c.Audiences) == 0 || len(c.Audiences) > 16 {
		return errors.New("invalid token issuer or audiences")
	}
	seen := make(map[string]bool, len(c.Audiences))
	for _, audience := range c.Audiences {
		if !validText(audience) || seen[audience] {
			return errors.New("invalid token audience")
		}
		seen[audience] = true
	}
	if !validKeyID(c.ActiveKeyID) || len(c.PrivateKey) != ed25519.PrivateKeySize || len(c.PublicKeys) == 0 {
		return errors.New("invalid token signing key")
	}
	if !bytes.Equal(c.PrivateKey, ed25519.NewKeyFromSeed(c.PrivateKey.Seed())) {
		return errors.New("invalid token signing key")
	}
	for id, key := range c.PublicKeys {
		if !validKeyID(id) || len(key) != ed25519.PublicKeySize {
			return errors.New("invalid token verification key")
		}
	}
	if !bytes.Equal(c.PublicKeys[c.ActiveKeyID], c.PrivateKey.Public().(ed25519.PublicKey)) {
		return errors.New("active token key mismatch")
	}
	return nil
}

func validText(s string) bool {
	if len(s) < 1 || len(s) > 256 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] == 0x7f {
			return false
		}
	}
	return true
}

func validKeyID(s string) bool {
	if len(s) < 1 || len(s) > 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		b := s[i]
		if !(b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' || b == '.' || b == '_' || b == '-') {
			return false
		}
	}
	return true
}

func (c Config) clone() Config {
	c.PrivateKey = append(ed25519.PrivateKey(nil), c.PrivateKey...)
	c.Audiences = append([]string(nil), c.Audiences...)
	keys := make(map[string]ed25519.PublicKey, len(c.PublicKeys))
	for id, key := range c.PublicKeys {
		keys[id] = append(ed25519.PublicKey(nil), key...)
	}
	c.PublicKeys = keys
	return c
}
