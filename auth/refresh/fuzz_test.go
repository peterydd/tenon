package refresh_test

import (
	"encoding/base64"
	"strings"
	"testing"

	"github.com/peterydd/tenon/auth/refresh"
)

func FuzzDigest(f *testing.F) {
	valid := base64.RawURLEncoding.EncodeToString(make([]byte, 32))
	f.Add(valid)
	f.Add(valid + "=")
	f.Add(valid[:12])
	f.Add("刷新-token-🔐")
	f.Add(strings.Repeat("A", 4096))
	f.Fuzz(func(t *testing.T, input string) {
		_, _ = refresh.Digest(input)
	})
}
