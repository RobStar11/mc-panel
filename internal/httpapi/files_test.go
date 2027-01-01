package httpapi

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/RobStar11/mc-panel/internal/database"
	"github.com/RobStar11/mc-panel/internal/docker"
	"github.com/RobStar11/mc-panel/internal/servers"
)

func TestFilesRequireAuthenticationAndCSRF(t *testing.T) {
	fake := &fakeServerService{}
	handler, _ := testServersRouter(t, fake)

	rec := authRequest(t, handler, http.MethodGet, "/api/v1/servers/1/files", "", nil, "")
	if rec.Code != http.StatusUnauthorized || errorCode(t, rec) != "unauthenticated" {
		t.Errorf("unauthenticated files = %d %q, want 401", rec.Code, rec.Body.String())
	}
	rec = authRequest(t, handler, http.MethodPut, "/api/v1/servers/1/files/content", `{"path":"a.txt","content":"x","sha256":"abc"}`, nil, "")
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("unauthenticated write = %d, want 401", rec.Code)
	}
	if len(fake.calls) != 0 {
		t.Fatalf("unauthenticated requests reached service: %v", fake.calls)
	}

	cookies, _ := loginAdmin(t, handler)
	rec = authRequest(t, handler, http.MethodPut, "/api/v1/servers/1/files/content", `{"path":"a.txt","content":"x","sha256":"abc"}`, cookies, "wrong")
	if rec.Code != http.StatusForbidden || errorCode(t, rec) != "csrf_failed" {
		t.Errorf("write with wrong CSRF = %d %q, want 403 csrf_failed", rec.Code, rec.Body.String())
	}
}

func TestFilesHandlersHappyPaths(t *testing.T) {
	fake := &fakeServerService{
		filesListing: servers.FileListing{
			Path: "world",
			Entries: []servers.FileEntry{
				{Path: "world/level.dat", Name: "level.dat", Size: 3},
				{Path: "world/region", Name: "region", Dir: true},
			},
		},
		textFile:      servers.TextFile{Path: "server.properties", Content: "motd=x\n", SHA256: strings.Repeat("a", 64), Size: 7},
		downloadBytes: []byte{0x00, 0x01, 0x02},
		downloadName:  "level.dat",
	}
	handler, _ := testServersRouter(t, fake)
	cookies, csrf := loginAdmin(t, handler)

	rec := authRequest(t, handler, http.MethodGet, "/api/v1/servers/2/files?path=world", "", cookies, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("list status = %d: %s", rec.Code, rec.Body.String())
	}
	var listing servers.FileListing
	if err := json.Unmarshal(rec.Body.Bytes(), &listing); err != nil {
		t.Fatalf("decode listing: %v", err)
	}
	if listing.Path != "world" || len(listing.Entries) != 2 || fake.lastFilePath != "world" {
		t.Errorf("listing = %+v lastPath=%q", listing, fake.lastFilePath)
	}

	rec = authRequest(t, handler, http.MethodGet, "/api/v1/servers/2/files/content?path=server.properties", "", cookies, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("read text status = %d: %s", rec.Code, rec.Body.String())
	}
	var text servers.TextFile
	if err := json.Unmarshal(rec.Body.Bytes(), &text); err != nil {
		t.Fatalf("decode text file: %v", err)
	}
	if text.Content != "motd=x\n" || text.SHA256 != strings.Repeat("a", 64) {
		t.Errorf("text file = %+v", text)
	}

	sha := strings.Repeat("b", 64)
	rec = authRequest(t, handler, http.MethodPut, "/api/v1/servers/2/files/content",
		`{"path":"server.properties","content":"motd=y\n","sha256":"`+sha+`"}`, cookies, csrf)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("write status = %d: %s, want 204", rec.Code, rec.Body.String())
	}
	if fake.lastFilePath != "server.properties" || fake.lastTextBody != "motd=y\n" || fake.lastTextSHA != sha {
		t.Errorf("write capture = path %q body %q sha %q", fake.lastFilePath, fake.lastTextBody, fake.lastTextSHA)
	}

	rec = authRequest(t, handler, http.MethodGet, "/api/v1/servers/2/files/download?path=world/level.dat", "", cookies, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("download status = %d: %s", rec.Code, rec.Body.String())
	}
	if !bytes.Equal(rec.Body.Bytes(), []byte{0x00, 0x01, 0x02}) {
		t.Errorf("download body = %v", rec.Body.Bytes())
	}
	if disp := rec.Header().Get("Content-Disposition"); !strings.Contains(disp, `filename="level.dat"`) {
		t.Errorf("disposition = %q", disp)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/octet-stream" {
		t.Errorf("content type = %q", ct)
	}
}

func TestFilesWriteErrorMapping(t *testing.T) {
	fake := &fakeServerService{}
	handler, _ := testServersRouter(t, fake)
	cookies, csrf := loginAdmin(t, handler)

	cases := []struct {
		err  error
		code int
		want string
	}{
		{servers.ErrInvalidFileRequest, http.StatusBadRequest, "invalid_file_request"},
		{docker.ErrServerSymlink, http.StatusBadRequest, "symlink_not_allowed"},
		{servers.ErrFileNotFound, http.StatusNotFound, "file_not_found"},
		{servers.ErrFileChanged, http.StatusConflict, "file_changed"},
		{servers.ErrFileTooLarge, http.StatusRequestEntityTooLarge, "file_too_large"},
		{servers.ErrBinaryFile, http.StatusUnprocessableEntity, "binary_file"},
	}
	for _, tc := range cases {
		fake.writeTextErr = tc.err
		rec := authRequest(t, handler, http.MethodPut, "/api/v1/servers/1/files/content",
			`{"path":"a.txt","content":"x","sha256":"`+strings.Repeat("c", 64)+`"}`, cookies, csrf)
		if rec.Code != tc.code || errorCode(t, rec) != tc.want {
			t.Errorf("error %v = %d %q, want %d %s", tc.err, rec.Code, rec.Body.String(), tc.code, tc.want)
		}
	}
}

func TestUploadHandlerMultipart(t *testing.T) {
	fake := &fakeServerService{}
	handler, _ := testServersRouter(t, fake)
	cookies, csrf := loginAdmin(t, handler)

	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	if err := writer.WriteField("path", "mods"); err != nil {
		t.Fatal(err)
	}
	part, err := writer.CreateFormFile("file", "plugin.jar")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write([]byte("jar-content")); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/v1/servers/5/files/upload", &body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	for _, cookie := range cookies {
		req.AddCookie(cookie)
	}
	req.Header.Set("X-CSRF-Token", csrf)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("upload status = %d: %s, want 204", rec.Code, rec.Body.String())
	}
	if fake.lastUploadDir != "mods" || fake.lastUploadName != "plugin.jar" || string(fake.lastUploadData) != "jar-content" {
		t.Errorf("upload capture = dir %q name %q data %q", fake.lastUploadDir, fake.lastUploadName, fake.lastUploadData)
	}
}

func TestUploadHandlerRejectsMissingFileAndNeverLogsContent(t *testing.T) {
	var logBuf bytes.Buffer
	fake := &fakeServerService{uploadErr: servers.ErrInvalidFileRequest}
	handler := NewRouter(Deps{
		DB:       testDB(t),
		DBDriver: database.DriverSQLite,
		Docker:   fakePinger{},
		Servers:  fake,
		Frontend: testFrontend(),
		Logger:   slog.New(slog.NewTextHandler(&logBuf, nil)),
	})
	cookies, csrf := loginAdmin(t, handler)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/servers/1/files/upload", strings.NewReader(""))
	req.Header.Set("Content-Type", "multipart/form-data; boundary=missing")
	for _, cookie := range cookies {
		req.AddCookie(cookie)
	}
	req.Header.Set("X-CSRF-Token", csrf)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest || errorCode(t, rec) != "invalid_file_request" {
		t.Fatalf("missing file = %d %q, want 400 invalid_file_request", rec.Code, rec.Body.String())
	}

	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, _ := writer.CreateFormFile("file", "secret-name.jar")
	_, _ = part.Write([]byte("secret-file-marker"))
	_ = writer.Close()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/servers/1/files/upload", &body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	for _, cookie := range cookies {
		req.AddCookie(cookie)
	}
	req.Header.Set("X-CSRF-Token", csrf)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("service error status = %d: %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(logBuf.String(), "secret-name.jar") || strings.Contains(logBuf.String(), "secret-file-marker") {
		t.Errorf("panel log leaked upload content: %s", logBuf.String())
	}
}
