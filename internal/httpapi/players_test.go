package httpapi

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/RobStar11/mc-panel/internal/database"
	"github.com/RobStar11/mc-panel/internal/servers"
)

func TestPlayersAndModerationRequireAuthenticationAndCSRF(t *testing.T) {
	fake := &fakeServerService{}
	handler, _ := testServersRouter(t, fake)

	rec := authRequest(t, handler, http.MethodGet, "/api/v1/servers/1/players", "", nil, "")
	if rec.Code != http.StatusUnauthorized || errorCode(t, rec) != "unauthenticated" {
		t.Errorf("unauthenticated players = %d %q, want 401 unauthenticated", rec.Code, rec.Body.String())
	}
	rec = authRequest(t, handler, http.MethodPost, "/api/v1/servers/1/moderation", `{"action":"kick","target":"Steve"}`, nil, "")
	if rec.Code != http.StatusUnauthorized || errorCode(t, rec) != "unauthenticated" {
		t.Errorf("unauthenticated moderation = %d %q, want 401 unauthenticated", rec.Code, rec.Body.String())
	}
	if len(fake.calls) != 0 {
		t.Fatalf("unauthenticated requests reached service: %v", fake.calls)
	}

	cookies, _ := loginAdmin(t, handler)
	rec = authRequest(t, handler, http.MethodGet, "/api/v1/servers/1/players", "", cookies, "")
	if rec.Code != http.StatusOK {
		t.Errorf("players GET without CSRF = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	rec = authRequest(t, handler, http.MethodPost, "/api/v1/servers/1/moderation", `{"action":"kick","target":"Steve"}`, cookies, "wrong-token")
	if rec.Code != http.StatusForbidden || errorCode(t, rec) != "csrf_failed" {
		t.Errorf("moderation with wrong CSRF = %d %q, want 403 csrf_failed", rec.Code, rec.Body.String())
	}
}

func TestPlayersHandlerReturnsSnapshot(t *testing.T) {
	fake := &fakeServerService{players: servers.Players{
		Running:       true,
		Online:        []string{"Steve"},
		Whitelist:     []string{"Steve", "Alex"},
		Ops:           []string{"Steve"},
		BannedPlayers: []string{"Griefer"},
		BannedIPs:     []string{"203.0.113.7"},
	}}
	handler, _ := testServersRouter(t, fake)
	cookies, _ := loginAdmin(t, handler)

	rec := authRequest(t, handler, http.MethodGet, "/api/v1/servers/3/players", "", cookies, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var got servers.Players
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode players: %v", err)
	}
	if !got.Running || len(got.Online) != 1 || got.Online[0] != "Steve" ||
		len(got.Whitelist) != 2 || len(got.Ops) != 1 ||
		len(got.BannedPlayers) != 1 || got.BannedPlayers[0] != "Griefer" ||
		len(got.BannedIPs) != 1 || got.BannedIPs[0] != "203.0.113.7" {
		t.Errorf("players = %+v", got)
	}
	if fake.lastID != 3 {
		t.Errorf("service lastID = %d, want 3", fake.lastID)
	}

	fake.playersErr = servers.ErrNotFound
	rec = authRequest(t, handler, http.MethodGet, "/api/v1/servers/3/players", "", cookies, "")
	if rec.Code != http.StatusNotFound || errorCode(t, rec) != "not_found" {
		t.Errorf("missing server players = %d %q, want 404 not_found", rec.Code, rec.Body.String())
	}
}

func TestModerationHandlerMapsActionsAndErrors(t *testing.T) {
	fake := &fakeServerService{}
	handler, _ := testServersRouter(t, fake)
	cookies, csrf := loginAdmin(t, handler)

	rec := authRequest(t, handler, http.MethodPost, "/api/v1/servers/4/moderation",
		`{"action":"ban","target":"Steve","reason":"griefing"}`, cookies, csrf)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d: %s, want 204", rec.Code, rec.Body.String())
	}
	want := servers.ModerationInput{Action: "ban", Target: "Steve", Reason: "griefing"}
	if fake.lastID != 4 || fake.lastModeration != want {
		t.Errorf("service call = id %d input %+v, want id 4 %+v", fake.lastID, fake.lastModeration, want)
	}

	cases := []struct {
		err  error
		code int
		want string
	}{
		{servers.ErrInvalidModeration, http.StatusBadRequest, "invalid_moderation"},
		{servers.ErrPlayerUnknown, http.StatusUnprocessableEntity, "player_unknown"},
		{servers.ErrServerNotRunning, http.StatusConflict, "server_not_running"},
		{servers.ErrNotFound, http.StatusNotFound, "not_found"},
	}
	for _, tc := range cases {
		fake.moderationErr = tc.err
		rec = authRequest(t, handler, http.MethodPost, "/api/v1/servers/4/moderation",
			`{"action":"kick","target":"Steve"}`, cookies, csrf)
		if rec.Code != tc.code || errorCode(t, rec) != tc.want {
			t.Errorf("error %v = %d %q, want %d %s", tc.err, rec.Code, rec.Body.String(), tc.code, tc.want)
		}
	}
	fake.moderationErr = nil

	rec = authRequest(t, handler, http.MethodPost, "/api/v1/servers/4/moderation",
		`{"action":"kick","target":"Steve","extra":true}`, cookies, csrf)
	if rec.Code != http.StatusBadRequest || errorCode(t, rec) != "invalid_request" {
		t.Errorf("unknown field = %d %q, want 400 invalid_request", rec.Code, rec.Body.String())
	}
}

func TestModerationHandlerNeverLogsTargetOrReason(t *testing.T) {
	var logBuf bytes.Buffer
	fake := &fakeServerService{moderationErr: servers.ErrInvalidModeration}
	handler := NewRouter(Deps{
		DB:       testDB(t),
		DBDriver: database.DriverSQLite,
		Docker:   fakePinger{},
		Servers:  fake,
		Frontend: testFrontend(),
		Logger:   slog.New(slog.NewTextHandler(&logBuf, nil)),
	})
	cookies, csrf := loginAdmin(t, handler)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/servers/1/moderation",
		strings.NewReader(`{"action":"ban","target":"SecretGrief","reason":"secret-reason-marker"}`))
	for _, cookie := range cookies {
		req.AddCookie(cookie)
	}
	req.Header.Set("X-CSRF-Token", csrf)
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(logBuf.String(), "SecretGrief") || strings.Contains(logBuf.String(), "secret-reason-marker") {
		t.Errorf("panel log leaked moderation content: %s", logBuf.String())
	}
}
