package httpapi

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"time"

	"github.com/RobStar11/mc-panel/internal/auth"
)

const (
	sessionCookieName  = "mc_panel_session"
	sessionTTL         = 24 * time.Hour
	csrfHeaderName     = "X-CSRF-Token"
	maxAuthBodyBytes   = 16 << 10
	authAttemptsLimit  = 10
	authAttemptsWindow = time.Minute
)

type authSessionContextKey struct{}

type authStatusResponse struct {
	SetupRequired bool `json:"setup_required"`
}

type authSessionResponse struct {
	User      auth.User `json:"user"`
	CSRFToken string    `json:"csrf_token"`
}

type credentialsRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

func authStatusHandler(store *auth.Store, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		hasUsers, err := store.HasUsers(r.Context())
		if err != nil {
			logger.Error("check initial setup failed", "error", err)
			writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "internal_error"})
			return
		}
		writeJSON(w, http.StatusOK, authStatusResponse{SetupRequired: !hasUsers})
	}
}

func authSetupHandler(store *auth.Store, limiter *attemptLimiter, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !allowAuthAttempt(w, r, limiter) {
			return
		}
		req, ok := decodeCredentials(w, r)
		if !ok {
			return
		}
		username, err := auth.NormalizeUsername(req.Username)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid_username"})
			return
		}
		if err := auth.ValidatePassword(req.Password); err != nil {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid_password"})
			return
		}

		hasUsers, err := store.HasUsers(r.Context())
		if err != nil {
			logger.Error("check initial setup failed", "error", err)
			writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "internal_error"})
			return
		}
		if hasUsers {
			writeJSON(w, http.StatusConflict, errorResponse{Error: "setup_complete"})
			return
		}

		passwordHash, err := auth.HashPassword(req.Password)
		if err != nil {
			logger.Error("hash password failed", "error", err)
			writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "internal_error"})
			return
		}
		user, err := store.CreateInitialAdmin(r.Context(), username, passwordHash)
		if errors.Is(err, auth.ErrSetupComplete) {
			writeJSON(w, http.StatusConflict, errorResponse{Error: "setup_complete"})
			return
		}
		if err != nil {
			logger.Error("create initial admin failed", "error", err)
			writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "internal_error"})
			return
		}

		token, csrfToken, err := issueSession(r.Context(), store, user.ID)
		if err != nil {
			logger.Error("create setup session failed", "error", err)
			writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "internal_error"})
			return
		}
		setSessionCookie(w, r, token)
		writeJSON(w, http.StatusCreated, authSessionResponse{User: user, CSRFToken: csrfToken})
	}
}

func authLoginHandler(store *auth.Store, limiter *attemptLimiter, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !allowAuthAttempt(w, r, limiter) {
			return
		}
		req, ok := decodeCredentials(w, r)
		if !ok {
			return
		}

		user, passwordHash, err := findUser(r.Context(), store, req.Username)
		if errors.Is(err, auth.ErrNotFound) {
			auth.VerifyDummyPassword(req.Password)
			writeJSON(w, http.StatusUnauthorized, errorResponse{Error: "invalid_credentials"})
			return
		}
		if err != nil {
			logger.Error("find user failed", "error", err)
			writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "internal_error"})
			return
		}
		valid, err := auth.VerifyPassword(req.Password, passwordHash)
		if err != nil {
			logger.Error("verify password hash failed", "error", err)
			writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "internal_error"})
			return
		}
		if !valid {
			writeJSON(w, http.StatusUnauthorized, errorResponse{Error: "invalid_credentials"})
			return
		}

		token, csrfToken, err := issueSession(r.Context(), store, user.ID)
		if err != nil {
			logger.Error("create login session failed", "error", err)
			writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "internal_error"})
			return
		}
		setSessionCookie(w, r, token)
		writeJSON(w, http.StatusOK, authSessionResponse{User: user, CSRFToken: csrfToken})
	}
}

func authSessionHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		session, ok := sessionFromContext(r.Context())
		if !ok {
			writeJSON(w, http.StatusUnauthorized, errorResponse{Error: "unauthenticated"})
			return
		}
		writeJSON(w, http.StatusOK, authSessionResponse{User: session.User, CSRFToken: session.CSRFToken})
	}
}

func authLogoutHandler(store *auth.Store, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		session, ok := sessionFromContext(r.Context())
		if !ok {
			writeJSON(w, http.StatusUnauthorized, errorResponse{Error: "unauthenticated"})
			return
		}
		if err := store.DeleteSession(r.Context(), session.ID); err != nil {
			logger.Error("delete session failed", "error", err)
			writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "internal_error"})
			return
		}
		clearSessionCookie(w, r)
		w.WriteHeader(http.StatusNoContent)
	}
}

func findUser(ctx context.Context, store *auth.Store, rawUsername string) (auth.User, string, error) {
	username, err := auth.NormalizeUsername(rawUsername)
	if err != nil {
		return auth.User{}, "", auth.ErrNotFound
	}
	return store.UserByUsername(ctx, username)
}

func issueSession(ctx context.Context, store *auth.Store, userID int64) (string, string, error) {
	token, err := auth.NewToken()
	if err != nil {
		return "", "", err
	}
	csrfToken, err := auth.NewToken()
	if err != nil {
		return "", "", err
	}
	if err := store.CreateSession(ctx, userID, auth.HashToken(token), csrfToken, time.Now().Add(sessionTTL)); err != nil {
		return "", "", err
	}
	return token, csrfToken, nil
}

func allowAuthAttempt(w http.ResponseWriter, r *http.Request, limiter *attemptLimiter) bool {
	ok, retryAfter := limiter.allow(clientIP(r))
	if ok {
		return true
	}
	seconds := int(retryAfter.Seconds())
	if seconds < 1 {
		seconds = 1
	}
	w.Header().Set("Retry-After", strconv.Itoa(seconds))
	writeJSON(w, http.StatusTooManyRequests, errorResponse{Error: "rate_limited"})
	return false
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err == nil {
		return host
	}
	if r.RemoteAddr == "" {
		return "unknown"
	}
	return r.RemoteAddr
}

func decodeCredentials(w http.ResponseWriter, r *http.Request) (credentialsRequest, bool) {
	r.Body = http.MaxBytesReader(w, r.Body, maxAuthBodyBytes)
	var req credentialsRequest
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid_request"})
		return credentialsRequest{}, false
	}
	return req, true
}

func setSessionCookie(w http.ResponseWriter, r *http.Request, token string) {
	// shortcut: Secure follows direct TLS only; add trusted-proxy/config handling if TLS terminates upstream.
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    token,
		Path:     "/",
		MaxAge:   int(sessionTTL.Seconds()),
		HttpOnly: true,
		Secure:   r.TLS != nil,
		SameSite: http.SameSiteStrictMode,
	})
}

func clearSessionCookie(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		Expires:  time.Unix(0, 0),
		HttpOnly: true,
		Secure:   r.TLS != nil,
		SameSite: http.SameSiteStrictMode,
	})
}

func requireAuth(store *auth.Store, logger *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			cookie, err := r.Cookie(sessionCookieName)
			if err != nil || cookie.Value == "" {
				writeJSON(w, http.StatusUnauthorized, errorResponse{Error: "unauthenticated"})
				return
			}
			session, err := store.SessionByTokenHash(r.Context(), auth.HashToken(cookie.Value), time.Now())
			if errors.Is(err, auth.ErrNotFound) {
				writeJSON(w, http.StatusUnauthorized, errorResponse{Error: "unauthenticated"})
				return
			}
			if err != nil {
				logger.Error("load session failed", "error", err)
				writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "internal_error"})
				return
			}
			ctx := context.WithValue(r.Context(), authSessionContextKey{}, session)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

func requireCSRF(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
			next.ServeHTTP(w, r)
			return
		}
		session, ok := sessionFromContext(r.Context())
		if !ok {
			writeJSON(w, http.StatusUnauthorized, errorResponse{Error: "unauthenticated"})
			return
		}
		headerToken := r.Header.Get(csrfHeaderName)
		if headerToken == "" || subtle.ConstantTimeCompare([]byte(headerToken), []byte(session.CSRFToken)) != 1 {
			writeJSON(w, http.StatusForbidden, errorResponse{Error: "csrf_failed"})
			return
		}
		next.ServeHTTP(w, r)
	})
}

func sessionFromContext(ctx context.Context) (auth.Session, bool) {
	session, ok := ctx.Value(authSessionContextKey{}).(auth.Session)
	return session, ok
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		headers := w.Header()
		headers.Set("X-Content-Type-Options", "nosniff")
		headers.Set("X-Frame-Options", "DENY")
		headers.Set("Referrer-Policy", "same-origin")
		headers.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		headers.Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; font-src 'self' data:; connect-src 'self'; base-uri 'self'; form-action 'self'; frame-ancestors 'none'")
		next.ServeHTTP(w, r)
	})
}
