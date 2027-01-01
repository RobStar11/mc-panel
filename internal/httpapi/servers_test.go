package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/RobStar11/mc-panel/internal/database"
	"github.com/RobStar11/mc-panel/internal/servers"
	"github.com/jmoiron/sqlx"
)

type fakeServerService struct {
	list      []servers.Server
	server    servers.Server
	op        servers.Operation
	err       error
	listErr   error
	getErr    error
	opErr     error
	updateErr error
	deleteErr error
	actionErr error

	lastInput     servers.Input
	lastID        int64
	lastDeleteVol bool
	lastConfirm   string
	lastAction    string
	calls         []string

	logs          []servers.LogLine
	logsErr       error
	logsStreamErr error
	logsStarted   chan<- struct{}
	logsWait      <-chan struct{}
	lastLogOpts   servers.LogOptions
	lastCommand   string
	consoleErr    error

	players        servers.Players
	playersErr     error
	moderationErr  error
	lastModeration servers.ModerationInput

	filesListing   servers.FileListing
	listFilesErr   error
	textFile       servers.TextFile
	readTextErr    error
	writeTextErr   error
	downloadBytes  []byte
	downloadName   string
	downloadErr    error
	uploadErr      error
	lastFilePath   string
	lastTextBody   string
	lastTextSHA    string
	lastUploadDir  string
	lastUploadName string
	lastUploadData []byte
}

func (f *fakeServerService) record(name string) {
	f.calls = append(f.calls, name)
}

func (f *fakeServerService) ListServers(ctx context.Context) ([]servers.Server, error) {
	f.record("list")
	return f.list, f.listErr
}

func (f *fakeServerService) GetServer(ctx context.Context, id int64) (servers.Server, error) {
	f.record("get")
	f.lastID = id
	return f.server, f.getErr
}

func (f *fakeServerService) Create(ctx context.Context, input servers.Input) (servers.Operation, error) {
	f.record("create")
	f.lastInput = input
	return f.op, f.err
}

func (f *fakeServerService) Update(ctx context.Context, id int64, input servers.Input) (servers.Server, error) {
	f.record("update")
	f.lastID = id
	f.lastInput = input
	return f.server, f.updateErr
}

func (f *fakeServerService) Delete(ctx context.Context, id int64, deleteVolume bool, confirm string) (servers.Operation, error) {
	f.record("delete")
	f.lastID = id
	f.lastDeleteVol = deleteVolume
	f.lastConfirm = confirm
	return f.op, f.deleteErr
}

func (f *fakeServerService) Start(ctx context.Context, id int64) (servers.Operation, error) {
	f.record("start")
	f.lastID = id
	f.lastAction = "start"
	return f.op, f.actionErr
}

func (f *fakeServerService) Stop(ctx context.Context, id int64) (servers.Operation, error) {
	f.record("stop")
	f.lastID = id
	f.lastAction = "stop"
	return f.op, f.actionErr
}

func (f *fakeServerService) Restart(ctx context.Context, id int64) (servers.Operation, error) {
	f.record("restart")
	f.lastID = id
	f.lastAction = "restart"
	return f.op, f.actionErr
}

func (f *fakeServerService) GetOperation(id int64) (servers.Operation, error) {
	f.record("operation")
	f.lastID = id
	return f.op, f.opErr
}

func (f *fakeServerService) StreamLogs(
	ctx context.Context,
	id int64,
	opts servers.LogOptions,
	ready func(),
	emit func(servers.LogLine) error,
) error {
	f.record("logs")
	f.lastID = id
	f.lastLogOpts = opts
	if f.logsErr != nil {
		return f.logsErr
	}
	if ready != nil {
		ready()
	}
	if f.logsStarted != nil {
		f.logsStarted <- struct{}{}
	}
	if f.logsWait != nil {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-f.logsWait:
		}
	}
	for _, line := range f.logs {
		if err := emit(line); err != nil {
			return err
		}
	}
	return f.logsStreamErr
}

func (f *fakeServerService) SendCommand(ctx context.Context, id int64, command string) error {
	f.record("console")
	f.lastID = id
	f.lastCommand = command
	return f.consoleErr
}

func (f *fakeServerService) GetPlayers(ctx context.Context, id int64) (servers.Players, error) {
	f.record("players")
	f.lastID = id
	return f.players, f.playersErr
}

func (f *fakeServerService) Moderate(ctx context.Context, id int64, input servers.ModerationInput) error {
	f.record("moderation")
	f.lastID = id
	f.lastModeration = input
	return f.moderationErr
}

func (f *fakeServerService) ListFiles(ctx context.Context, id int64, path string) (servers.FileListing, error) {
	f.record("list_files")
	f.lastID = id
	f.lastFilePath = path
	return f.filesListing, f.listFilesErr
}

func (f *fakeServerService) ReadTextFile(ctx context.Context, id int64, path string) (servers.TextFile, error) {
	f.record("read_text")
	f.lastID = id
	f.lastFilePath = path
	return f.textFile, f.readTextErr
}

func (f *fakeServerService) WriteTextFile(ctx context.Context, id int64, path, content, sha string) error {
	f.record("write_text")
	f.lastID = id
	f.lastFilePath = path
	f.lastTextBody = content
	f.lastTextSHA = sha
	return f.writeTextErr
}

func (f *fakeServerService) DownloadFile(ctx context.Context, id int64, path string) ([]byte, string, error) {
	f.record("download")
	f.lastID = id
	f.lastFilePath = path
	return f.downloadBytes, f.downloadName, f.downloadErr
}

func (f *fakeServerService) UploadFile(ctx context.Context, id int64, dir, filename string, content []byte) error {
	f.record("upload")
	f.lastID = id
	f.lastUploadDir = dir
	f.lastUploadName = filename
	f.lastUploadData = content
	return f.uploadErr
}

func testServersRouter(t *testing.T, svc ServerService) (http.Handler, *sqlx.DB) {
	t.Helper()
	db := testDB(t)
	handler := NewRouter(Deps{
		DB:       db,
		DBDriver: database.DriverSQLite,
		Docker:   fakePinger{},
		Servers:  svc,
		Frontend: testFrontend(),
		Logger:   slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	return handler, db
}

func loginAdmin(t *testing.T, handler http.Handler) ([]*http.Cookie, string) {
	t.Helper()
	rec := authRequest(t, handler, http.MethodPost, "/api/v1/auth/setup", credentialsBody(t, "admin", testAdminPassword), nil, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("setup status = %d: %s", rec.Code, rec.Body.String())
	}
	cookie := findCookie(t, rec, sessionCookieName)
	var session authSessionResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &session); err != nil {
		t.Fatalf("decode setup response: %v", err)
	}
	return []*http.Cookie{cookie}, session.CSRFToken
}

func validServerBody() string {
	return `{"name":"Survival","type":"PAPER","version":"LATEST","eulaAccepted":true,` +
		`"ports":[{"containerPort":25565,"protocol":"tcp","hostPort":25570}],` +
		`"cpuLimitCores":1.5,"memoryLimitBytes":1073741824,"storageLimitBytes":2147483648,` +
		`"env":{"DIFFICULTY":"hard"}}`
}

func TestServerRoutesRequireAuthenticationAndCSRF(t *testing.T) {
	fake := &fakeServerService{list: []servers.Server{{ID: 1, Name: "Survival"}}}
	handler, _ := testServersRouter(t, fake)

	for _, tc := range []struct {
		method string
		target string
		body   string
	}{
		{http.MethodGet, "/api/v1/servers", ""},
		{http.MethodPost, "/api/v1/servers", validServerBody()},
		{http.MethodGet, "/api/v1/servers/1", ""},
		{http.MethodPut, "/api/v1/servers/1", validServerBody()},
		{http.MethodDelete, "/api/v1/servers/1?deleteVolume=true&confirm=Survival", ""},
		{http.MethodPost, "/api/v1/servers/1/start", ""},
		{http.MethodGet, "/api/v1/operations/1", ""},
	} {
		rec := authRequest(t, handler, tc.method, tc.target, tc.body, nil, "")
		if rec.Code != http.StatusUnauthorized || errorCode(t, rec) != "unauthenticated" {
			t.Errorf("%s %s = %d %q, want 401 unauthenticated", tc.method, tc.target, rec.Code, rec.Body.String())
		}
	}

	cookies, _ := loginAdmin(t, handler)
	for _, tc := range []struct {
		method string
		target string
		body   string
	}{
		{http.MethodPost, "/api/v1/servers", validServerBody()},
		{http.MethodPut, "/api/v1/servers/1", validServerBody()},
		{http.MethodDelete, "/api/v1/servers/1?deleteVolume=true&confirm=Survival", ""},
		{http.MethodPost, "/api/v1/servers/1/start", ""},
		{http.MethodPost, "/api/v1/servers/1/stop", ""},
		{http.MethodPost, "/api/v1/servers/1/restart", ""},
	} {
		rec := authRequest(t, handler, tc.method, tc.target, tc.body, cookies, "")
		if rec.Code != http.StatusForbidden || errorCode(t, rec) != "csrf_failed" {
			t.Errorf("%s %s without CSRF = %d %q, want 403 csrf_failed", tc.method, tc.target, rec.Code, rec.Body.String())
		}
		rec = authRequest(t, handler, tc.method, tc.target, tc.body, cookies, "wrong-token")
		if rec.Code != http.StatusForbidden || errorCode(t, rec) != "csrf_failed" {
			t.Errorf("%s %s wrong CSRF = %d %q, want 403 csrf_failed", tc.method, tc.target, rec.Code, rec.Body.String())
		}
	}
	if len(fake.calls) != 0 {
		t.Errorf("rejected requests reached service: %v", fake.calls)
	}
}

func TestServerCRUDHandlers(t *testing.T) {
	fake := &fakeServerService{
		list: []servers.Server{{ID: 2, Name: "Creative"}},
		server: servers.Server{
			ID: 2, Name: "Creative", Configured: true, Type: "PAPER", Version: "LATEST",
			Ports: []servers.Port{{ContainerPort: 25565, Protocol: "tcp", HostPort: 25570}},
			Env:   map[string]string{},
		},
		op: servers.Operation{ID: 9, Type: servers.OperationCreate, ServerID: 2, Phase: servers.PhaseQueued},
	}
	handler, _ := testServersRouter(t, fake)
	cookies, csrf := loginAdmin(t, handler)

	rec := authRequest(t, handler, http.MethodGet, "/api/v1/servers", "", cookies, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("list status = %d: %s", rec.Code, rec.Body.String())
	}
	var list []servers.Server
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if len(list) != 1 || list[0].ID != 2 || list[0].Name != "Creative" {
		t.Errorf("list = %+v", list)
	}

	rec = authRequest(t, handler, http.MethodGet, "/api/v1/servers/2", "", cookies, "")
	if rec.Code != http.StatusOK || fake.lastID != 2 {
		t.Fatalf("get = %d (id %d): %s", rec.Code, fake.lastID, rec.Body.String())
	}
	var got servers.Server
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || got.Name != "Creative" {
		t.Errorf("get body = %+v, %v", got, err)
	}

	rec = authRequest(t, handler, http.MethodPost, "/api/v1/servers", validServerBody(), cookies, csrf)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("create status = %d: %s", rec.Code, rec.Body.String())
	}
	var op servers.Operation
	if err := json.Unmarshal(rec.Body.Bytes(), &op); err != nil || op.ID != 9 || op.Phase != servers.PhaseQueued {
		t.Errorf("create body = %+v, %v", op, err)
	}
	input := fake.lastInput
	if input.Name != "Survival" || input.Type != "PAPER" || input.Version != "LATEST" || !input.EULA {
		t.Errorf("create input = %+v", input)
	}
	if len(input.Ports) != 1 || input.Ports[0] != (servers.Port{ContainerPort: 25565, Protocol: "tcp", HostPort: 25570}) {
		t.Errorf("create ports = %+v", input.Ports)
	}
	if input.CPULimitCores == nil || *input.CPULimitCores != 1.5 ||
		input.MemoryLimitBytes == nil || *input.MemoryLimitBytes != 1073741824 ||
		input.StorageLimitBytes == nil || *input.StorageLimitBytes != 2147483648 {
		t.Errorf("create limits = %+v", input)
	}
	if input.Env["DIFFICULTY"] != "hard" {
		t.Errorf("create env = %+v", input.Env)
	}

	rec = authRequest(t, handler, http.MethodPut, "/api/v1/servers/2", validServerBody(), cookies, csrf)
	if rec.Code != http.StatusOK {
		t.Fatalf("update status = %d: %s", rec.Code, rec.Body.String())
	}
	if fake.lastID != 2 || fake.lastInput.Name != "Survival" {
		t.Errorf("update call id=%d input=%+v", fake.lastID, fake.lastInput)
	}

	rec = authRequest(t, handler, http.MethodDelete, "/api/v1/servers/2?deleteVolume=true&confirm=Creative", "", cookies, csrf)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("delete status = %d: %s", rec.Code, rec.Body.String())
	}
	if fake.lastID != 2 || !fake.lastDeleteVol || fake.lastConfirm != "Creative" {
		t.Errorf("delete call id=%d volume=%v confirm=%q", fake.lastID, fake.lastDeleteVol, fake.lastConfirm)
	}

	rec = authRequest(t, handler, http.MethodDelete, "/api/v1/servers/2?deleteVolume=false&confirm=Creative", "", cookies, csrf)
	if rec.Code != http.StatusAccepted || fake.lastDeleteVol {
		t.Errorf("delete keep volume = %d volume=%v", rec.Code, fake.lastDeleteVol)
	}
	for _, bad := range []string{
		"/api/v1/servers/2?confirm=Creative",
		"/api/v1/servers/2?deleteVolume=yes&confirm=Creative",
		"/api/v1/servers/2?deleteVolume=true",
	} {
		rec = authRequest(t, handler, http.MethodDelete, bad, "", cookies, csrf)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("delete %s = %d, want 400", bad, rec.Code)
		}
	}

	for _, action := range []string{"start", "stop", "restart"} {
		fake.lastAction = ""
		rec = authRequest(t, handler, http.MethodPost, "/api/v1/servers/2/"+action, "", cookies, csrf)
		if rec.Code != http.StatusAccepted {
			t.Errorf("%s status = %d: %s", action, rec.Code, rec.Body.String())
		}
		if fake.lastID != 2 || fake.lastAction != action {
			t.Errorf("%s call id=%d action=%q", action, fake.lastID, fake.lastAction)
		}
	}

	rec = authRequest(t, handler, http.MethodGet, "/api/v1/operations/9", "", cookies, "")
	if rec.Code != http.StatusOK || fake.lastID != 9 {
		t.Errorf("operation = %d id=%d: %s", rec.Code, fake.lastID, rec.Body.String())
	}
}

func TestServerHandlerValidationAndErrors(t *testing.T) {
	fake := &fakeServerService{
		list:   []servers.Server{},
		server: servers.Server{ID: 1, Name: "Survival"},
		op:     servers.Operation{ID: 3, Type: servers.OperationStart, ServerID: 1, Phase: servers.PhaseQueued},
	}
	handler, _ := testServersRouter(t, fake)
	cookies, csrf := loginAdmin(t, handler)

	// Nil list encodes as an empty JSON array.
	fake.list = nil
	rec := authRequest(t, handler, http.MethodGet, "/api/v1/servers", "", cookies, "")
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != "[]" {
		t.Errorf("nil list body = %q, status %d", rec.Body.String(), rec.Code)
	}

	for _, tc := range []struct {
		name   string
		method string
		target string
		body   string
		want   int
		code   string
	}{
		{"malformed json", http.MethodPost, "/api/v1/servers", "{", http.StatusBadRequest, "invalid_request"},
		{"unknown field", http.MethodPost, "/api/v1/servers", `{"name":"x","unknown":1}`, http.StatusBadRequest, "invalid_request"},
		{"invalid id", http.MethodGet, "/api/v1/servers/abc", "", http.StatusBadRequest, "invalid_request"},
		{"zero id", http.MethodGet, "/api/v1/servers/0", "", http.StatusBadRequest, "invalid_request"},
		{"invalid operation id", http.MethodGet, "/api/v1/operations/-1", "", http.StatusBadRequest, "invalid_request"},
	} {
		rec := authRequest(t, handler, tc.method, tc.target, tc.body, cookies, csrf)
		if rec.Code != tc.want || errorCode(t, rec) != tc.code {
			t.Errorf("%s = %d %q, want %d %q", tc.name, rec.Code, rec.Body.String(), tc.want, tc.code)
		}
	}

	fake.err = servers.ErrEULARequired
	rec = authRequest(t, handler, http.MethodPost, "/api/v1/servers", validServerBody(), cookies, csrf)
	if rec.Code != http.StatusBadRequest || errorCode(t, rec) != "eula_required" {
		t.Errorf("eula error = %d %q", rec.Code, rec.Body.String())
	}

	errorCases := []struct {
		err  error
		code string
		want int
	}{
		{servers.ErrInvalidName, "invalid_name", http.StatusBadRequest},
		{servers.ErrNameTaken, "name_taken", http.StatusConflict},
		{servers.ErrPortInUse, "port_in_use", http.StatusConflict},
		{servers.ErrServerRunning, "server_running", http.StatusConflict},
		{servers.ErrInsufficientCapacity, "insufficient_capacity", http.StatusConflict},
		{servers.ErrOperationInProgress, "operation_in_progress", http.StatusConflict},
		{servers.ErrNotFound, "not_found", http.StatusNotFound},
		{servers.ErrOperationNotFound, "operation_not_found", http.StatusNotFound},
		{servers.ErrNameConfirmation, "name_confirmation_mismatch", http.StatusBadRequest},
		{servers.ErrDockerUnavailable, "docker_unavailable", http.StatusServiceUnavailable},
		{servers.ErrDockerOperation, "docker_error", http.StatusBadGateway},
		{errors.New("boom"), "internal_error", http.StatusInternalServerError},
	}
	for _, tc := range errorCases {
		fake.getErr = tc.err
		rec := authRequest(t, handler, http.MethodGet, "/api/v1/servers/1", "", cookies, "")
		if rec.Code != tc.want || errorCode(t, rec) != tc.code {
			t.Errorf("error %v = %d %q, want %d %q", tc.err, rec.Code, rec.Body.String(), tc.want, tc.code)
		}
	}

	fake.opErr = servers.ErrOperationNotFound
	rec = authRequest(t, handler, http.MethodGet, "/api/v1/operations/99", "", cookies, "")
	if rec.Code != http.StatusNotFound || errorCode(t, rec) != "operation_not_found" {
		t.Errorf("missing operation = %d %q", rec.Code, rec.Body.String())
	}
}

func TestServerRoutesReturnUnavailableWithoutService(t *testing.T) {
	handler, _ := testServersRouter(t, nil)
	cookies, csrf := loginAdmin(t, handler)

	for _, tc := range []struct {
		method string
		target string
		body   string
	}{
		{http.MethodGet, "/api/v1/servers", ""},
		{http.MethodPost, "/api/v1/servers", validServerBody()},
		{http.MethodGet, "/api/v1/servers/1", ""},
		{http.MethodPut, "/api/v1/servers/1", validServerBody()},
		{http.MethodDelete, "/api/v1/servers/1?deleteVolume=true&confirm=x", ""},
		{http.MethodPost, "/api/v1/servers/1/start", ""},
		{http.MethodGet, "/api/v1/operations/1", ""},
	} {
		rec := authRequest(t, handler, tc.method, tc.target, tc.body, cookies, csrf)
		if rec.Code != http.StatusServiceUnavailable || errorCode(t, rec) != "service_unavailable" {
			t.Errorf("%s %s = %d %q, want 503 service_unavailable", tc.method, tc.target, rec.Code, rec.Body.String())
		}
	}
}
