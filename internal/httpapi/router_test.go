package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/RobStar11/mc-panel/internal/database"
	"github.com/jmoiron/sqlx"
)

type fakePinger struct {
	err error
}

func (f fakePinger) Ping(context.Context) error {
	return f.err
}

func testDB(t *testing.T) *sqlx.DB {
	t.Helper()
	db, err := database.Open(context.Background(), database.Config{
		Driver: database.DriverSQLite,
		DSN:    filepath.Join(t.TempDir(), "panel.db"),
	})
	if err != nil {
		t.Fatalf("database.Open() error = %v", err)
	}
	if _, err := database.Migrate(context.Background(), db, database.DriverSQLite, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatalf("database.Migrate() error = %v", err)
	}
	t.Cleanup(func() {
		_ = db.Close()
	})
	return db
}

func testFrontend() fstest.MapFS {
	return fstest.MapFS{
		".gitkeep":      &fstest.MapFile{},
		"index.html":    &fstest.MapFile{Data: []byte("<html>mc-panel</html>")},
		"assets/app.js": &fstest.MapFile{Data: []byte("console.log('mc-panel')")},
	}
}

func testRouter(t *testing.T, db *sqlx.DB, pinger DockerPinger, frontend fstest.MapFS) http.Handler {
	t.Helper()
	return NewRouter(Deps{
		DB:       db,
		DBDriver: database.DriverSQLite,
		Docker:   pinger,
		Frontend: frontend,
		Logger:   slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
}

func request(t *testing.T, handler http.Handler, method, target string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, target, nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func TestHealthReportsOK(t *testing.T) {
	handler := testRouter(t, testDB(t), fakePinger{}, testFrontend())

	rec := request(t, handler, http.MethodGet, "/api/v1/health")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json; charset=utf-8" {
		t.Errorf("Content-Type = %q", ct)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", cc)
	}

	var body healthResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if body.Status != "ok" {
		t.Errorf("status = %q, want ok", body.Status)
	}
	if body.Components.Database.Status != "ok" || body.Components.Database.Engine != "sqlite" {
		t.Errorf("database = %+v", body.Components.Database)
	}
	if body.Components.Docker.Status != "ok" {
		t.Errorf("docker = %+v", body.Components.Docker)
	}
}

func TestHealthReportsDegradedWhenDockerUnavailable(t *testing.T) {
	handler := testRouter(t, testDB(t), fakePinger{err: context.DeadlineExceeded}, testFrontend())

	rec := request(t, handler, http.MethodGet, "/api/v1/health")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	var body healthResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if body.Status != "degraded" {
		t.Errorf("status = %q, want degraded", body.Status)
	}
	if body.Components.Docker.Status != "unavailable" {
		t.Errorf("docker = %+v", body.Components.Docker)
	}
	if body.Components.Database.Status != "ok" {
		t.Errorf("database = %+v", body.Components.Database)
	}
}

func TestHealthReportsUnhealthyWhenDatabaseClosed(t *testing.T) {
	db := testDB(t)
	if err := db.Close(); err != nil {
		t.Fatalf("db.Close() error = %v", err)
	}
	handler := testRouter(t, db, fakePinger{}, testFrontend())

	rec := request(t, handler, http.MethodGet, "/api/v1/health")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusServiceUnavailable)
	}
	var body healthResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if body.Status != "unhealthy" {
		t.Errorf("status = %q, want unhealthy", body.Status)
	}
	if body.Components.Database.Status != "error" {
		t.Errorf("database = %+v", body.Components.Database)
	}
}

func TestUnknownAPIRouteReturnsJSON404(t *testing.T) {
	handler := testRouter(t, testDB(t), fakePinger{}, testFrontend())

	for _, target := range []string{"/api/v1/missing", "/api/v2/missing", "/api"} {
		rec := request(t, handler, http.MethodGet, target)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("%s status = %d, want %d", target, rec.Code, http.StatusNotFound)
		}
		if ct := rec.Header().Get("Content-Type"); ct != "application/json; charset=utf-8" {
			t.Errorf("%s Content-Type = %q", target, ct)
		}
		var body errorResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("%s decode response: %v", target, err)
		}
		if body.Error != "not_found" {
			t.Errorf("%s error = %q, want not_found", target, body.Error)
		}
	}
}

func TestFrontendServesSPAAndAssets(t *testing.T) {
	handler := testRouter(t, testDB(t), fakePinger{}, testFrontend())

	tests := []struct {
		name      string
		target    string
		wantCode  int
		wantBody  string
		wantCache string
	}{
		{
			name:      "index",
			target:    "/",
			wantCode:  http.StatusOK,
			wantBody:  "<html>mc-panel</html>",
			wantCache: "no-cache",
		},
		{
			name:      "spa fallback",
			target:    "/servers/example",
			wantCode:  http.StatusOK,
			wantBody:  "<html>mc-panel</html>",
			wantCache: "no-cache",
		},
		{
			name:      "asset",
			target:    "/assets/app.js",
			wantCode:  http.StatusOK,
			wantBody:  "console.log('mc-panel')",
			wantCache: "public, max-age=31536000, immutable",
		},
		{
			name:     "missing asset",
			target:   "/assets/missing.js",
			wantCode: http.StatusNotFound,
		},
		{
			name:     "missing file with extension",
			target:   "/favicon.ico",
			wantCode: http.StatusNotFound,
		},
		{
			name:     "hidden file",
			target:   "/.gitkeep",
			wantCode: http.StatusNotFound,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := request(t, handler, http.MethodGet, tt.target)
			if rec.Code != tt.wantCode {
				t.Fatalf("status = %d, want %d", rec.Code, tt.wantCode)
			}
			if tt.wantBody != "" && !strings.Contains(rec.Body.String(), tt.wantBody) {
				t.Errorf("body = %q, want contains %q", rec.Body.String(), tt.wantBody)
			}
			if tt.wantCache != "" && rec.Header().Get("Cache-Control") != tt.wantCache {
				t.Errorf("Cache-Control = %q, want %q", rec.Header().Get("Cache-Control"), tt.wantCache)
			}
		})
	}
}

func TestFrontendRejectsUnsupportedMethod(t *testing.T) {
	handler := testRouter(t, testDB(t), fakePinger{}, testFrontend())

	rec := request(t, handler, http.MethodPost, "/")
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusMethodNotAllowed)
	}
	if allow := rec.Header().Get("Allow"); allow != "GET, HEAD" {
		t.Errorf("Allow = %q, want GET, HEAD", allow)
	}
}

func TestFrontendNotBuiltReturnsServiceUnavailable(t *testing.T) {
	handler := testRouter(t, testDB(t), fakePinger{}, fstest.MapFS{
		".gitkeep": &fstest.MapFile{},
	})

	rec := request(t, handler, http.MethodGet, "/")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusServiceUnavailable)
	}
	if !strings.Contains(rec.Body.String(), "Frontend assets are not built") {
		t.Errorf("body = %q", rec.Body.String())
	}
}
