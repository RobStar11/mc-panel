package auth

import (
	"strings"
	"testing"
)

func TestHashAndVerifyPassword(t *testing.T) {
	hash, err := HashPassword("correct horse battery staple")
	if err != nil {
		t.Fatalf("HashPassword() error = %v", err)
	}
	if hash == "correct horse battery staple" || !strings.HasPrefix(hash, "pbkdf2-sha256$") {
		t.Fatalf("HashPassword() = %q, want pbkdf2 hash", hash)
	}

	ok, err := VerifyPassword("correct horse battery staple", hash)
	if err != nil {
		t.Fatalf("VerifyPassword() error = %v", err)
	}
	if !ok {
		t.Error("VerifyPassword() = false, want true")
	}

	ok, err = VerifyPassword("wrong password", hash)
	if err != nil {
		t.Fatalf("VerifyPassword(wrong) error = %v", err)
	}
	if ok {
		t.Error("VerifyPassword(wrong) = true, want false")
	}
}

func TestVerifyPasswordRejectsMalformedHash(t *testing.T) {
	for _, encoded := range []string{
		"",
		"plain",
		"pbkdf2-sha256$abc$c2FsdA$a2V5",
		"pbkdf2-sha256$600000$***$a2V5",
		"pbkdf2-sha256$600000$c2FsdA$***",
		"pbkdf2-sha256$0$c2FsdA$a2V5",
	} {
		if _, err := VerifyPassword("password", encoded); err == nil {
			t.Errorf("VerifyPassword(%q) error = nil, want error", encoded)
		}
	}
}
