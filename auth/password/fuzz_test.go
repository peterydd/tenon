package password_test

import (
	"testing"

	"github.com/peterydd/tenon/auth/password"
)

func FuzzVerifyNeverPanics(f *testing.F) {
	h, err := password.New(password.Config{Memory: 8192, Iterations: 1, Parallelism: 1, SaltLength: 16, KeyLength: 16})
	if err != nil {
		f.Fatal(err)
	}
	for _, seed := range []string{"$argon2id$v=19$m=8192,t=1,p=1$AAECAwQFBgcICQoLDA0ODw$AAECAwQFBgcICQoLDA0ODw", "", "$argon2id$", "garbage"} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, encoded string) {
		_, _ = h.Verify("password", encoded)
		_, _ = h.NeedsRehash(encoded)
	})
}
