package auth

import (
	"errors"
	"strings"
	"testing"
)

func TestNormalizeUsername(t *testing.T) {
	got, err := NormalizeUsername("  Admin.User-1_2  ")
	if err != nil {
		t.Fatalf("NormalizeUsername() error = %v", err)
	}
	if got != "admin.user-1_2" {
		t.Errorf("NormalizeUsername() = %q, want admin.user-1_2", got)
	}

	for _, value := range []string{"", "ab", strings.Repeat("a", 33), "bad name", "admin!"} {
		if _, err := NormalizeUsername(value); !errors.Is(err, ErrInvalidUsername) {
			t.Errorf("NormalizeUsername(%q) error = %v, want ErrInvalidUsername", value, err)
		}
	}
}

func TestValidatePassword(t *testing.T) {
	if err := ValidatePassword("123456789012"); err != nil {
		t.Errorf("ValidatePassword(12 chars) error = %v", err)
	}
	if err := ValidatePassword("short"); !errors.Is(err, ErrInvalidPassword) {
		t.Errorf("ValidatePassword(short) error = %v, want ErrInvalidPassword", err)
	}
	if err := ValidatePassword(strings.Repeat("a", 257)); !errors.Is(err, ErrInvalidPassword) {
		t.Errorf("ValidatePassword(long) error = %v, want ErrInvalidPassword", err)
	}
}
