package auth

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/RobStar11/mc-panel/internal/database"
	"github.com/jmoiron/sqlx"
)

const RoleAdmin = "admin"

var (
	ErrNotFound      = errors.New("auth record not found")
	ErrSetupComplete = errors.New("initial setup already complete")
)

type User struct {
	ID       int64  `db:"id" json:"id"`
	Username string `db:"username" json:"username"`
	Role     string `db:"role" json:"role"`
}

type Session struct {
	ID        int64
	CSRFToken string
	ExpiresAt time.Time
	User      User
}

type Store struct {
	db     *sqlx.DB
	driver database.Driver
}

func NewStore(db *sqlx.DB, driver database.Driver) *Store {
	return &Store{db: db, driver: driver}
}

func (s *Store) HasUsers(ctx context.Context) (bool, error) {
	var count int
	if err := s.db.GetContext(ctx, &count, "SELECT COUNT(*) FROM users"); err != nil {
		return false, fmt.Errorf("count users: %w", err)
	}
	return count > 0, nil
}

func (s *Store) CreateInitialAdmin(ctx context.Context, username, passwordHash string) (User, error) {
	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return User{}, fmt.Errorf("begin initial admin transaction: %w", err)
	}
	defer tx.Rollback()

	if s.driver == database.DriverPostgres {
		if _, err := tx.ExecContext(ctx, "LOCK TABLE users IN EXCLUSIVE MODE"); err != nil {
			return User{}, fmt.Errorf("lock users table: %w", err)
		}
	}

	var count int
	if err := tx.GetContext(ctx, &count, "SELECT COUNT(*) FROM users"); err != nil {
		return User{}, fmt.Errorf("count users: %w", err)
	}
	if count > 0 {
		return User{}, ErrSetupComplete
	}

	var id int64
	err = tx.GetContext(ctx, &id,
		s.query("INSERT INTO users (username, password_hash, role) VALUES (?, ?, ?) RETURNING id"),
		username, passwordHash, RoleAdmin,
	)
	if err != nil {
		return User{}, fmt.Errorf("insert initial admin: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return User{}, fmt.Errorf("commit initial admin: %w", err)
	}
	return User{ID: id, Username: username, Role: RoleAdmin}, nil
}

func (s *Store) UserByUsername(ctx context.Context, username string) (User, string, error) {
	var row struct {
		ID           int64  `db:"id"`
		Username     string `db:"username"`
		PasswordHash string `db:"password_hash"`
		Role         string `db:"role"`
	}
	err := s.db.GetContext(ctx, &row,
		s.query("SELECT id, username, password_hash, role FROM users WHERE username = ?"),
		username,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, "", ErrNotFound
	}
	if err != nil {
		return User{}, "", fmt.Errorf("find user: %w", err)
	}
	return User{ID: row.ID, Username: row.Username, Role: row.Role}, row.PasswordHash, nil
}

func (s *Store) CreateSession(ctx context.Context, userID int64, tokenHash, csrfToken string, expiresAt time.Time) error {
	_, err := s.db.ExecContext(ctx,
		s.query("INSERT INTO sessions (token_hash, csrf_token, user_id, expires_at) VALUES (?, ?, ?, ?)"),
		tokenHash, csrfToken, userID, expiresAt.Unix(),
	)
	if err != nil {
		return fmt.Errorf("create session: %w", err)
	}
	return nil
}

func (s *Store) SessionByTokenHash(ctx context.Context, tokenHash string, now time.Time) (Session, error) {
	var row struct {
		ID        int64  `db:"id"`
		CSRFToken string `db:"csrf_token"`
		ExpiresAt int64  `db:"expires_at"`
		UserID    int64  `db:"user_id"`
		Username  string `db:"username"`
		Role      string `db:"role"`
	}
	err := s.db.GetContext(ctx, &row, s.query(
		`SELECT s.id, s.csrf_token, s.expires_at, u.id AS user_id, u.username, u.role
		 FROM sessions s
		 JOIN users u ON u.id = s.user_id
		 WHERE s.token_hash = ? AND s.expires_at > ?`,
	), tokenHash, now.Unix())
	if errors.Is(err, sql.ErrNoRows) {
		return Session{}, ErrNotFound
	}
	if err != nil {
		return Session{}, fmt.Errorf("find session: %w", err)
	}
	return Session{
		ID:        row.ID,
		CSRFToken: row.CSRFToken,
		ExpiresAt: time.Unix(row.ExpiresAt, 0),
		User:      User{ID: row.UserID, Username: row.Username, Role: row.Role},
	}, nil
}

func (s *Store) DeleteSession(ctx context.Context, id int64) error {
	if _, err := s.db.ExecContext(ctx, s.query("DELETE FROM sessions WHERE id = ?"), id); err != nil {
		return fmt.Errorf("delete session: %w", err)
	}
	return nil
}

func (s *Store) DeleteExpiredSessions(ctx context.Context, now time.Time) error {
	if _, err := s.db.ExecContext(ctx, s.query("DELETE FROM sessions WHERE expires_at <= ?"), now.Unix()); err != nil {
		return fmt.Errorf("delete expired sessions: %w", err)
	}
	return nil
}

func (s *Store) query(query string) string {
	if s.driver != database.DriverPostgres {
		return query
	}
	var b strings.Builder
	position := 1
	for _, r := range query {
		if r == '?' {
			b.WriteByte('$')
			b.WriteString(strconv.Itoa(position))
			position++
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}
