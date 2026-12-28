package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/RobStar11/mc-panel/internal/database"
)

func TestPostgresAuthFlow(t *testing.T) {
	dsn := os.Getenv("MC_PANEL_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("MC_PANEL_TEST_POSTGRES_DSN is not set")
	}

	ctx := context.Background()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	admin, err := database.Open(ctx, database.Config{Driver: database.DriverPostgres, DSN: dsn})
	if err != nil {
		t.Fatalf("open postgres: %v", err)
	}
	t.Cleanup(func() { _ = admin.Close() })

	schema := fmt.Sprintf("mc_panel_test_%d_%d", os.Getpid(), time.Now().UnixNano())
	if _, err := admin.ExecContext(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatalf("create schema: %v", err)
	}
	t.Cleanup(func() {
		_, _ = admin.ExecContext(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
	})

	schemaDSN, err := postgresSchemaDSN(dsn, schema)
	if err != nil {
		t.Fatalf("build schema DSN: %v", err)
	}
	db, err := database.Open(ctx, database.Config{Driver: database.DriverPostgres, DSN: schemaDSN})
	if err != nil {
		t.Fatalf("open postgres schema: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	applied, err := database.Migrate(ctx, db, database.DriverPostgres, logger)
	if err != nil {
		t.Fatalf("Migrate() error = %v", err)
	}
	if applied != 2 {
		t.Fatalf("first Migrate() applied = %d, want 2", applied)
	}
	applied, err = database.Migrate(ctx, db, database.DriverPostgres, logger)
	if err != nil {
		t.Fatalf("second Migrate() error = %v", err)
	}
	if applied != 0 {
		t.Fatalf("second Migrate() applied = %d, want 0", applied)
	}

	handler := NewRouter(Deps{
		DB:       db,
		DBDriver: database.DriverPostgres,
		Docker:   fakePinger{},
		Frontend: testFrontend(),
		Logger:   logger,
	})

	rec := authRequest(t, handler, http.MethodGet, "/api/v1/auth/status", "", nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var status authStatusResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &status); err != nil {
		t.Fatalf("decode status: %v", err)
	}
	if !status.SetupRequired {
		t.Error("SetupRequired = false, want true")
	}

	rec = authRequest(t, handler, http.MethodPost, "/api/v1/auth/setup", credentialsBody(t, "admin", testAdminPassword), nil, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("setup status = %d: %s", rec.Code, rec.Body.String())
	}
	cookie := findCookie(t, rec, sessionCookieName)
	var session authSessionResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &session); err != nil {
		t.Fatalf("decode setup response: %v", err)
	}

	rec = authRequest(t, handler, http.MethodGet, "/api/v1/auth/session", "", []*http.Cookie{cookie}, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("session status = %d: %s", rec.Code, rec.Body.String())
	}
	var loaded authSessionResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &loaded); err != nil {
		t.Fatalf("decode session: %v", err)
	}
	if loaded.CSRFToken != session.CSRFToken || loaded.User != session.User {
		t.Errorf("session = %+v, want %+v", loaded, session)
	}

	rec = authRequest(t, handler, http.MethodPost, "/api/v1/auth/logout", "", []*http.Cookie{cookie}, "")
	if rec.Code != http.StatusForbidden || errorCode(t, rec) != "csrf_failed" {
		t.Errorf("logout without CSRF = %d %s", rec.Code, rec.Body.String())
	}

	rec = authRequest(t, handler, http.MethodPost, "/api/v1/auth/logout", "", []*http.Cookie{cookie}, session.CSRFToken)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("logout status = %d: %s", rec.Code, rec.Body.String())
	}
	rec = authRequest(t, handler, http.MethodGet, "/api/v1/auth/session", "", []*http.Cookie{cookie}, "")
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("session after logout = %d, want 401", rec.Code)
	}

	rec = authRequest(t, handler, http.MethodPost, "/api/v1/auth/login", credentialsBody(t, "admin", testAdminPassword), nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("login status = %d: %s", rec.Code, rec.Body.String())
	}
}

func postgresSchemaDSN(dsn, schema string) (string, error) {
	parsed, err := url.Parse(dsn)
	if err != nil {
		return "", err
	}
	if parsed.Scheme != "postgres" && parsed.Scheme != "postgresql" {
		return "", fmt.Errorf("DSN must use the postgres:// or postgresql:// URL scheme")
	}
	query := parsed.Query()
	query.Set("search_path", schema)
	parsed.RawQuery = query.Encode()
	return parsed.String(), nil
}
