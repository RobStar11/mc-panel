package auth

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/RobStar11/mc-panel/internal/database"
)

func testStore(t *testing.T) *Store {
	t.Helper()
	db, err := database.Open(context.Background(), database.Config{
		Driver: database.DriverSQLite,
		DSN:    filepath.Join(t.TempDir(), "panel.db"),
	})
	if err != nil {
		t.Fatalf("database.Open() error = %v", err)
	}
	t.Cleanup(func() {
		_ = db.Close()
	})
	if _, err := database.Migrate(context.Background(), db, database.DriverSQLite, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatalf("database.Migrate() error = %v", err)
	}
	return NewStore(db, database.DriverSQLite)
}

func TestStoreInitialAdminAndSessions(t *testing.T) {
	ctx := context.Background()
	store := testStore(t)

	hasUsers, err := store.HasUsers(ctx)
	if err != nil || hasUsers {
		t.Fatalf("HasUsers() = %v, %v; want false, nil", hasUsers, err)
	}

	user, err := store.CreateInitialAdmin(ctx, "admin", "hash")
	if err != nil {
		t.Fatalf("CreateInitialAdmin() error = %v", err)
	}
	if user.ID == 0 || user.Username != "admin" || user.Role != RoleAdmin {
		t.Errorf("CreateInitialAdmin() = %+v", user)
	}
	if _, err := store.CreateInitialAdmin(ctx, "other", "hash"); !errors.Is(err, ErrSetupComplete) {
		t.Errorf("second CreateInitialAdmin() error = %v, want ErrSetupComplete", err)
	}

	found, passwordHash, err := store.UserByUsername(ctx, "admin")
	if err != nil {
		t.Fatalf("UserByUsername() error = %v", err)
	}
	if found != user || passwordHash != "hash" {
		t.Errorf("UserByUsername() = %+v, %q", found, passwordHash)
	}
	if _, _, err := store.UserByUsername(ctx, "missing"); !errors.Is(err, ErrNotFound) {
		t.Errorf("UserByUsername(missing) error = %v, want ErrNotFound", err)
	}

	now := time.Unix(1_700_000_000, 0)
	if err := store.CreateSession(ctx, user.ID, "token-hash", "csrf", now.Add(time.Hour)); err != nil {
		t.Fatalf("CreateSession() error = %v", err)
	}
	session, err := store.SessionByTokenHash(ctx, "token-hash", now)
	if err != nil {
		t.Fatalf("SessionByTokenHash() error = %v", err)
	}
	if session.CSRFToken != "csrf" || session.User != user {
		t.Errorf("SessionByTokenHash() = %+v", session)
	}
	if _, err := store.SessionByTokenHash(ctx, "token-hash", now.Add(2*time.Hour)); !errors.Is(err, ErrNotFound) {
		t.Errorf("expired SessionByTokenHash() error = %v, want ErrNotFound", err)
	}

	if err := store.CreateSession(ctx, user.ID, "expired", "csrf2", now); err != nil {
		t.Fatalf("CreateSession(expired) error = %v", err)
	}
	if err := store.DeleteExpiredSessions(ctx, now); err != nil {
		t.Fatalf("DeleteExpiredSessions() error = %v", err)
	}
	if _, err := store.SessionByTokenHash(ctx, "expired", now.Add(-time.Hour)); !errors.Is(err, ErrNotFound) {
		t.Errorf("deleted SessionByTokenHash() error = %v, want ErrNotFound", err)
	}

	if err := store.DeleteSession(ctx, session.ID); err != nil {
		t.Fatalf("DeleteSession() error = %v", err)
	}
	if _, err := store.SessionByTokenHash(ctx, "token-hash", now); !errors.Is(err, ErrNotFound) {
		t.Errorf("deleted SessionByTokenHash() error = %v, want ErrNotFound", err)
	}
}

func TestPostgresQueryRebindsPlaceholders(t *testing.T) {
	store := NewStore(nil, database.DriverPostgres)
	if got := store.query("SELECT * FROM users WHERE username = ? AND id = ?"); got != "SELECT * FROM users WHERE username = $1 AND id = $2" {
		t.Errorf("query() = %q", got)
	}
}
