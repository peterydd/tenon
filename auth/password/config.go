package password

// Config controls Argon2id's cost and output sizes. Memory is measured in KiB.
type Config struct {
	Memory      uint32
	Iterations  uint32
	Parallelism uint8
	SaltLength  uint32
	KeyLength   uint32
}

// DefaultConfig returns the recommended Argon2id cost parameters.
func DefaultConfig() Config {
	return Config{Memory: 65536, Iterations: 3, Parallelism: 2, SaltLength: 16, KeyLength: 32}
}

func (c Config) validate() error {
	if c.Memory < 8192 || c.Memory > 262144 || c.Iterations < 1 || c.Iterations > 10 || c.Parallelism < 1 || c.Parallelism > 16 || c.SaltLength < 16 || c.SaltLength > 64 || c.KeyLength < 16 || c.KeyLength > 64 {
		return errInvalidConfig
	}
	if uint64(c.Memory) < uint64(8)*uint64(c.Parallelism) {
		return errInvalidConfig
	}
	return nil
}
