package httpapi

import (
	"bytes"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/RobStar11/mc-panel/internal/database"
	"github.com/RobStar11/mc-panel/internal/servers"
)

func TestLogsAndConsoleRequireAuthenticationAndCSRF(t *testing.T) {
	fake := &fakeServerService{}
	handler, _ := testServersRouter(t, fake)

	rec := authRequest(t, handler, http.MethodGet, "/api/v1/servers/1/logs/stream", "", nil, "")
	if rec.Code != http.StatusUnauthorized || errorCode(t, rec) != "unauthenticated" {
		t.Errorf("unauthenticated logs = %d %q, want 401 unauthenticated", rec.Code, rec.Body.String())
	}
	rec = authRequest(t, handler, http.MethodPost, "/api/v1/servers/1/console", `{"command":"list"}`, nil, "")
	if rec.Code != http.StatusUnauthorized || errorCode(t, rec) != "unauthenticated" {
		t.Errorf("unauthenticated console = %d %q, want 401 unauthenticated", rec.Code, rec.Body.String())
	}
	if len(fake.calls) != 0 {
		t.Fatalf("unauthenticated requests reached service: %v", fake.calls)
	}

	cookies, _ := loginAdmin(t, handler)
	rec = authRequest(t, handler, http.MethodGet, "/api/v1/servers/1/logs/stream", "", cookies, "")
	if rec.Code != http.StatusOK {
		t.Errorf("logs GET without CSRF = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	for _, token := range []string{"", "wrong-token"} {
		rec = authRequest(t, handler, http.MethodPost, "/api/v1/servers/1/console", `{"command":"list"}`, cookies, token)
		if rec.Code != http.StatusForbidden || errorCode(t, rec) != "csrf_failed" {
			t.Errorf("console with token %q = %d %q, want 403 csrf_failed", token, rec.Code, rec.Body.String())
		}
	}
	if len(fake.calls) != 1 || fake.calls[0] != "logs" {
		t.Errorf("service calls = %v, want only logs", fake.calls)
	}
}

func TestLogsStreamHandler(t *testing.T) {
	fake := &fakeServerService{
		logs: []servers.LogLine{
			{Stream: "stdout", Line: "Hello world"},
			{Stream: "stderr", Line: "Warning line"},
		},
	}
	handler, _ := testServersRouter(t, fake)
	cookies, _ := loginAdmin(t, handler)

	rec := authRequest(t, handler, http.MethodGet, "/api/v1/servers/2/logs/stream?tail=50&search=Needle", "", cookies, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Content-Type"); got != "text/event-stream; charset=utf-8" {
		t.Errorf("Content-Type = %q", got)
	}
	if rec.Header().Get("Cache-Control") != "no-cache" || rec.Header().Get("X-Accel-Buffering") != "no" {
		t.Errorf("stream headers = %v", rec.Header())
	}
	if fake.lastID != 2 || fake.lastLogOpts.Tail != 50 || fake.lastLogOpts.Search != "Needle" {
		t.Errorf("service call = id %d opts %+v", fake.lastID, fake.lastLogOpts)
	}
	body := rec.Body.String()
	wantEvents := []string{
		`data: {"type":"log","data":{"stream":"stdout","line":"Hello world"}}`,
		`data: {"type":"log","data":{"stream":"stderr","line":"Warning line"}}`,
	}
	for _, want := range wantEvents {
		if !strings.Contains(body, want+"\n\n") {
			t.Errorf("body = %q, missing event %q", body, want)
		}
	}
	if !strings.HasPrefix(body, wantEvents[0]) {
		t.Errorf("body = %q, want first event %q", body, wantEvents[0])
	}

	for _, target := range []string{
		"/api/v1/servers/2/logs/stream?tail=0",
		"/api/v1/servers/2/logs/stream?tail=2001",
		"/api/v1/servers/2/logs/stream?tail=abc",
	} {
		before := len(fake.calls)
		rec := authRequest(t, handler, http.MethodGet, target, "", cookies, "")
		if rec.Code != http.StatusBadRequest || errorCode(t, rec) != "invalid_request" {
			t.Errorf("GET %s = %d %q, want 400 invalid_request", target, rec.Code, rec.Body.String())
		}
		if len(fake.calls) != before {
			t.Errorf("GET %s reached service", target)
		}
	}
}

func TestLogsStreamErrorsBeforeStart(t *testing.T) {
	tests := []struct {
		name     string
		err      error
		wantCode int
		wantBody string
	}{
		{"container missing", servers.ErrContainerNotFound, http.StatusNotFound, "container_not_found"},
		{"invalid options", servers.ErrInvalidLogOptions, http.StatusBadRequest, "invalid_request"},
		{"docker unavailable", servers.ErrDockerUnavailable, http.StatusServiceUnavailable, "docker_unavailable"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := &fakeServerService{logsErr: tt.err}
			handler, _ := testServersRouter(t, fake)
			cookies, _ := loginAdmin(t, handler)
			rec := authRequest(t, handler, http.MethodGet, "/api/v1/servers/2/logs/stream", "", cookies, "")
			if rec.Code != tt.wantCode || errorCode(t, rec) != tt.wantBody {
				t.Errorf("response = %d %q, want %d %q", rec.Code, rec.Body.String(), tt.wantCode, tt.wantBody)
			}
			if ct := rec.Header().Get("Content-Type"); strings.Contains(ct, "text/event-stream") {
				t.Errorf("error response used SSE content type %q", ct)
			}
		})
	}
}

func TestConsoleHandler(t *testing.T) {
	fake := &fakeServerService{}
	handler, _ := testServersRouter(t, fake)
	cookies, csrf := loginAdmin(t, handler)

	rec := authRequest(t, handler, http.MethodPost, "/api/v1/servers/2/console", `{"command":"say hello"}`, cookies, csrf)
	if rec.Code != http.StatusNoContent || rec.Body.Len() != 0 {
		t.Fatalf("console response = %d %q, want 204 empty", rec.Code, rec.Body.String())
	}
	if fake.lastID != 2 || fake.lastCommand != "say hello" {
		t.Errorf("service call = id %d command %q", fake.lastID, fake.lastCommand)
	}

	for _, body := range []string{`{"command":`, `{"command":"list","extra":true}`, `[]`} {
		before := len(fake.calls)
		rec := authRequest(t, handler, http.MethodPost, "/api/v1/servers/2/console", body, cookies, csrf)
		if rec.Code != http.StatusBadRequest || errorCode(t, rec) != "invalid_request" {
			t.Errorf("body %q response = %d %q, want 400 invalid_request", body, rec.Code, rec.Body.String())
		}
		if len(fake.calls) != before {
			t.Errorf("body %q reached service", body)
		}
	}

	errorCases := []struct {
		name     string
		err      error
		wantCode int
		wantBody string
	}{
		{"invalid command", servers.ErrInvalidCommand, http.StatusBadRequest, "invalid_command"},
		{"not running", servers.ErrServerNotRunning, http.StatusConflict, "server_not_running"},
		{"console unavailable", servers.ErrConsoleUnavailable, http.StatusConflict, "console_unavailable"},
		{"server missing", servers.ErrNotFound, http.StatusNotFound, "not_found"},
		{"docker operation", servers.ErrDockerOperation, http.StatusBadGateway, "docker_error"},
	}
	for _, tc := range errorCases {
		t.Run(tc.name, func(t *testing.T) {
			fake := &fakeServerService{consoleErr: tc.err}
			handler, _ := testServersRouter(t, fake)
			cookies, csrf := loginAdmin(t, handler)
			rec := authRequest(t, handler, http.MethodPost, "/api/v1/servers/2/console", `{"command":"list"}`, cookies, csrf)
			if rec.Code != tc.wantCode || errorCode(t, rec) != tc.wantBody {
				t.Errorf("response = %d %q, want %d %q", rec.Code, rec.Body.String(), tc.wantCode, tc.wantBody)
			}
		})
	}
}

func TestConsoleCommandIsNotLogged(t *testing.T) {
	const secret = "say super-secret-token-123"
	for _, tc := range []struct {
		name       string
		consoleErr error
	}{
		{name: "success"},
		{name: "docker error", consoleErr: errors.New("docker exec failed")},
		{name: "invalid command", consoleErr: servers.ErrInvalidCommand},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var logs bytes.Buffer
			logger := slog.New(slog.NewTextHandler(&logs, nil))
			fake := &fakeServerService{consoleErr: tc.consoleErr}
			handler := NewRouter(Deps{
				DB:       testDB(t),
				DBDriver: database.DriverSQLite,
				Docker:   fakePinger{},
				Servers:  fake,
				Frontend: testFrontend(),
				Logger:   logger,
				Shutdown: make(chan struct{}),
			})
			cookies, csrf := loginAdmin(t, handler)
			rec := authRequest(t, handler, http.MethodPost, "/api/v1/servers/2/console", `{"command":"`+secret+`"}`, cookies, csrf)
			if rec.Code != http.StatusNoContent && tc.consoleErr == nil {
				t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
			}
			output := logs.String()
			if strings.Contains(output, secret) || strings.Contains(output, "super-secret-token") {
				t.Errorf("logs contain command text: %s", output)
			}
			if !strings.Contains(output, "/api/v1/servers/2/console") {
				t.Errorf("request log missing console path: %s", output)
			}
		})
	}
}

func TestLogsStreamStopsOnShutdown(t *testing.T) {
	shutdown := make(chan struct{})
	started := make(chan struct{}, 1)
	wait := make(chan struct{})
	fake := &fakeServerService{logsStarted: started, logsWait: wait}
	handler := NewRouter(Deps{
		DB:       testDB(t),
		DBDriver: database.DriverSQLite,
		Docker:   fakePinger{},
		Servers:  fake,
		Frontend: testFrontend(),
		Logger:   slog.New(slog.NewTextHandler(io.Discard, nil)),
		Shutdown: shutdown,
	})
	cookies, _ := loginAdmin(t, handler)

	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		done <- authRequest(t, handler, http.MethodGet, "/api/v1/servers/2/logs/stream", "", cookies, "")
	}()

	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("log stream did not start")
	}
	close(shutdown)

	select {
	case rec := <-done:
		if rec.Code != http.StatusOK {
			t.Errorf("status = %d, want 200", rec.Code)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("log stream did not stop on shutdown")
	}
}
