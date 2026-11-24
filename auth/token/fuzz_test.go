package token

import (
	"context"
	"testing"
)

func FuzzVerifyRejectsArbitraryInput(f *testing.F) {
	f.Add("a.b.c")
	f.Add("secret credential")
	f.Add("")
	f.Fuzz(func(t *testing.T, raw string) {
		m, _ := manager(t)
		_, err := m.Verify(context.Background(), raw)
		if err == nil {
			t.Fatal("arbitrary input accepted")
		}
	})
}
