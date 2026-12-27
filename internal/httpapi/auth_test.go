package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/RobStar11/mc-panel/internal/auth"
	"github.com/jmoiron/sqlx"
)

const testAdminPassword = "correct-horse-123"

func testAuthRouter(t *testing.T) (http.Handler, *sqlx.DB) {
	t.Helper()
	db := testDB(t)
	return testRouter(t, db, fakePinger{}, testFrontend()), db
}

func credentialsBody(t *testing.T, username, password string) string {
	t.Helper()
	body, err := json.Marshal(credentialsRequest{Username: username, Password: password})
	if err != nil {
		t.Fatalf("marshal credentials: %v", err)
	}
	return string(body)
}

func authRequest(t *testing.T, handler http.Handler, method, target, body string, cookies []*http.Cookie, csrfToken string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for _, cookie := range cookies {
		req.AddCookie(cookie)
	}
	if csrfToken != "" {
		req.Header.Set(csrfHeaderName, csrfToken)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func findCookie(t *testing.T, rec *httptest.ResponseRecorder, name string) *http.Cookie {
	t.Helper()
	for _, cookie := range rec.Result().Cookies() {
		if cookie.Name == name {
			return cookie
		}
	}
	t.Fatalf("response has no %q cookie", name)
	return nil
}

func errorCode(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var body errorResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode error response: %v", err)
	}
	return body.Error
}

func TestAuthSetupCreatesAdminAndSession(t *testing.T) {
	handler, db := testAuthRouter(t)

	rec := authRequest(t, handler, http.MethodGet, "/api/v1/auth/status", "", nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	var status authStatusResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &status); err != nil {
		t.Fatalf("decode status: %v", err)
	}
	if !status.SetupRequired {
		t.Error("SetupRequired = false, want true")
	}

	rec = authRequest(t, handler, http.MethodPost, "/api/v1/auth/setup", credentialsBody(t, "Admin", testAdminPassword), nil, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("setup status = %d, want %d: %s", rec.Code, http.StatusCreated, rec.Body.String())
	}
	var session authSessionResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &session); err != nil {
		t.Fatalf("decode setup response: %v", err)
	}
	if session.User.Username != "admin" || session.User.Role != auth.RoleAdmin || session.CSRFToken == "" {
		t.Errorf("setup response = %+v", session)
	}

	cookie := findCookie(t, rec, sessionCookieName)
	if !cookie.HttpOnly {
		t.Error("session cookie is not HttpOnly")
	}
	if cookie.SameSite != http.SameSiteStrictMode {
		t.Errorf("session cookie SameSite = %v, want Strict", cookie.SameSite)
	}
	if cookie.Path != "/" || cookie.MaxAge != int(sessionTTL.Seconds()) || cookie.Value == "" {
		t.Errorf("session cookie = %+v", cookie)
	}

	var count int
	if err := db.Get(&count, "SELECT COUNT(*) FROM users"); err != nil {
		t.Fatalf("count users: %v", err)
	}
	if count != 1 {
		t.Errorf("users count = %d, want 1", count)
	}
	var passwordHash string
	if err := db.Get(&passwordHash, "SELECT password_hash FROM users WHERE username = 'admin'"); err != nil {
		t.Fatalf("read password hash: %v", err)
	}
	if passwordHash == testAdminPassword || !strings.HasPrefix(passwordHash, "pbkdf2-sha256$") {
		t.Errorf("stored password hash = %q", passwordHash)
	}
	valid, err := auth.VerifyPassword(testAdminPassword, passwordHash)
	if err != nil || !valid {
		t.Errorf("VerifyPassword(stored hash) = %v, %v; want true, nil", valid, err)
	}

	rec = authRequest(t, handler, http.MethodGet, "/api/v1/auth/status", "", nil, "")
	if err := json.Unmarshal(rec.Body.Bytes(), &status); err != nil {
		t.Fatalf("decode status: %v", err)
	}
	if status.SetupRequired {
		t.Error("SetupRequired = true after setup, want false")
	}

	rec = authRequest(t, handler, http.MethodPost, "/api/v1/auth/setup", credentialsBody(t, "other", testAdminPassword), nil, "")
	if rec.Code != http.StatusConflict || errorCode(t, rec) != "setup_complete" {
		t.Errorf("second setup = %d %q, want 409 setup_complete", rec.Code, rec.Body.String())
	}
}

func TestAuthSessionAndLogoutRequireSessionAndCSRF(t *testing.T) {
	handler, _ := testAuthRouter(t)

	rec := authRequest(t, handler, http.MethodGet, "/api/v1/auth/session", "", nil, "")
	if rec.Code != http.StatusUnauthorized || errorCode(t, rec) != "unauthenticated" {
		t.Errorf("unauthenticated session = %d %q", rec.Code, rec.Body.String())
	}
	rec = authRequest(t, handler, http.MethodPost, "/api/v1/auth/logout", "", nil, "")
	if rec.Code != http.StatusUnauthorized || errorCode(t, rec) != "unauthenticated" {
		t.Errorf("unauthenticated logout = %d %q", rec.Code, rec.Body.String())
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
		t.Fatalf("decode session response: %v", err)
	}
	if loaded.User != session.User || loaded.CSRFToken != session.CSRFToken {
		t.Errorf("loaded session = %+v, want %+v", loaded, session)
	}

	rec = authRequest(t, handler, http.MethodPost, "/api/v1/auth/logout", "", []*http.Cookie{cookie}, "")
	if rec.Code != http.StatusForbidden || errorCode(t, rec) != "csrf_failed" {
		t.Errorf("logout without CSRF = %d %q", rec.Code, rec.Body.String())
	}
	rec = authRequest(t, handler, http.MethodPost, "/api/v1/auth/logout", "", []*http.Cookie{cookie}, "wrong-token")
	if rec.Code != http.StatusForbidden || errorCode(t, rec) != "csrf_failed" {
		t.Errorf("logout with wrong CSRF = %d %q", rec.Code, rec.Body.String())
	}

	rec = authRequest(t, handler, http.MethodPost, "/api/v1/auth/logout", "", []*http.Cookie{cookie}, session.CSRFToken)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("logout status = %d: %s", rec.Code, rec.Body.String())
	}
	cleared := findCookie(t, rec, sessionCookieName)
	if cleared.MaxAge != -1 || cleared.Value != "" {
		t.Errorf("cleared session cookie = %+v", cleared)
	}

	rec = authRequest(t, handler, http.MethodGet, "/api/v1/auth/session", "", []*http.Cookie{cookie}, "")
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("session after logout = %d, want 401", rec.Code)
	}
}

func TestAuthLogin(t *testing.T) {
	handler, _ := testAuthRouter(t)

	rec := authRequest(t, handler, http.MethodPost, "/api/v1/auth/setup", credentialsBody(t, "admin", testAdminPassword), nil, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("setup status = %d: %s", rec.Code, rec.Body.String())
	}

	for _, credentials := range []credentialsRequest{
		{Username: "admin", Password: "wrong-password-123"},
		{Username: "missing", Password: "wrong-password-123"},
		{Username: "bad name", Password: "wrong-password-123"},
	} {
		rec = authRequest(t, handler, http.MethodPost, "/api/v1/auth/login", credentialsBody(t, credentials.Username, credentials.Password), nil, "")
		if rec.Code != http.StatusUnauthorized || errorCode(t, rec) != "invalid_credentials" {
			t.Errorf("login(%q) = %d %q, want 401 invalid_credentials", credentials.Username, rec.Code, rec.Body.String())
		}
	}

	rec = authRequest(t, handler, http.MethodPost, "/api/v1/auth/login", credentialsBody(t, "ADMIN", testAdminPassword), nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("login status = %d: %s", rec.Code, rec.Body.String())
	}
	var session authSessionResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &session); err != nil {
		t.Fatalf("decode login response: %v", err)
	}
	cookie := findCookie(t, rec, sessionCookieName)
	rec = authRequest(t, handler, http.MethodGet, "/api/v1/auth/session", "", []*http.Cookie{cookie}, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("session after login status = %d: %s", rec.Code, rec.Body.String())
	}
}

func TestAuthLoginRateLimited(t *testing.T) {
	handler, _ := testAuthRouter(t)

	for i := 0; i < authAttemptsLimit; i++ {
		rec := authRequest(t, handler, http.MethodPost, "/api/v1/auth/login", "{", nil, "")
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("attempt %d status = %d, want 400", i+1, rec.Code)
		}
	}
	rec := authRequest(t, handler, http.MethodPost, "/api/v1/auth/login", "{", nil, "")
	if rec.Code != http.StatusTooManyRequests || errorCode(t, rec) != "rate_limited" {
		t.Errorf("rate limited = %d %q, want 429 rate_limited", rec.Code, rec.Body.String())
	}
	if retryAfter := rec.Header().Get("Retry-After"); retryAfter == "" {
		t.Error("Retry-After header is empty")
	}
}

func TestAuthSetupValidation(t *testing.T) {
	handler, _ := testAuthRouter(t)

	tests := []struct {
		body string
		code string
	}{
		{body: "{", code: "invalid_request"},
		{body: credentialsBody(t, "ab", testAdminPassword), code: "invalid_username"},
		{body: credentialsBody(t, "bad name", testAdminPassword), code: "invalid_username"},
		{body: credentialsBody(t, "admin", "short"), code: "invalid_password"},
		{body: fmt.Sprintf(`{"username":"admin","password":%q,"extra":true}`, testAdminPassword), code: "invalid_request"},
	}
	for _, tt := range tests {
		rec := authRequest(t, handler, http.MethodPost, "/api/v1/auth/setup", tt.body, nil, "")
		if rec.Code != http.StatusBadRequest || errorCode(t, rec) != tt.code {
			t.Errorf("setup(%s) = %d %q, want 400 %s", tt.body, rec.Code, rec.Body.String(), tt.code)
		}
	}
}

func TestSecurityHeadersAndPublicEndpoints(t *testing.T) {
	handler, _ := testAuthRouter(t)

	for _, target := range []string{"/api/v1/health", "/api/v1/auth/status"} {
		rec := authRequest(t, handler, http.MethodGet, target, "", nil, "")
		if rec.Code != http.StatusOK {
			t.Errorf("%s status = %d, want 200", target, rec.Code)
		}
		if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
			t.Errorf("%s X-Content-Type-Options = %q", target, got)
		}
		if got := rec.Header().Get("X-Frame-Options"); got != "DENY" {
			t.Errorf("%s X-Frame-Options = %q", target, got)
		}
		if csp := rec.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "frame-ancestors 'none'") {
			t.Errorf("%s Content-Security-Policy = %q", target, csp)
		}
	}
}

func TestAuthSessionExpires(t *testing.T) {
	handler, db := testAuthRouter(t)

	rec := authRequest(t, handler, http.MethodPost, "/api/v1/auth/setup", credentialsBody(t, "admin", testAdminPassword), nil, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("setup status = %d: %s", rec.Code, rec.Body.String())
	}
	cookie := findCookie(t, rec, sessionCookieName)

	if _, err := db.Exec("UPDATE sessions SET expires_at = ?", time.Now().Add(-time.Minute).Unix()); err != nil {
		t.Fatalf("expire session: %v", err)
	}
	rec = authRequest(t, handler, http.MethodGet, "/api/v1/auth/session", "", []*http.Cookie{cookie}, "")
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("expired session status = %d, want 401", rec.Code)
	}
}
