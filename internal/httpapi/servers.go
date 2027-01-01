package httpapi

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/RobStar11/mc-panel/internal/servers"
	"github.com/go-chi/chi/v5"
)

const maxServerBodyBytes = 1 << 20

// ServerService is the server lifecycle surface used by the HTTP handlers.
type ServerService interface {
	ListServers(ctx context.Context) ([]servers.Server, error)
	GetServer(ctx context.Context, id int64) (servers.Server, error)
	Create(ctx context.Context, input servers.Input) (servers.Operation, error)
	Update(ctx context.Context, id int64, input servers.Input) (servers.Server, error)
	Delete(ctx context.Context, id int64, deleteVolume bool, confirm string) (servers.Operation, error)
	Start(ctx context.Context, id int64) (servers.Operation, error)
	Stop(ctx context.Context, id int64) (servers.Operation, error)
	Restart(ctx context.Context, id int64) (servers.Operation, error)
	GetOperation(id int64) (servers.Operation, error)
	StreamLogs(
		ctx context.Context,
		id int64,
		opts servers.LogOptions,
		ready func(),
		emit func(servers.LogLine) error,
	) error
	SendCommand(ctx context.Context, id int64, command string) error
	GetPlayers(ctx context.Context, id int64) (servers.Players, error)
	Moderate(ctx context.Context, id int64, input servers.ModerationInput) error
	ListFiles(ctx context.Context, id int64, path string) (servers.FileListing, error)
	ReadTextFile(ctx context.Context, id int64, path string) (servers.TextFile, error)
	WriteTextFile(ctx context.Context, id int64, path, content, sha256 string) error
	DownloadFile(ctx context.Context, id int64, path string) ([]byte, string, error)
	UploadFile(ctx context.Context, id int64, dir, filename string, content []byte) error
}

type serverRequest struct {
	Name              string            `json:"name"`
	Type              string            `json:"type"`
	Version           string            `json:"version"`
	EULA              bool              `json:"eulaAccepted"`
	Ports             []servers.Port    `json:"ports"`
	CPULimitCores     *float64          `json:"cpuLimitCores"`
	MemoryLimitBytes  *int64            `json:"memoryLimitBytes"`
	StorageLimitBytes *int64            `json:"storageLimitBytes"`
	Env               map[string]string `json:"env"`
}

func (req serverRequest) input() servers.Input {
	return servers.Input{
		Name:              req.Name,
		Type:              req.Type,
		Version:           req.Version,
		EULA:              req.EULA,
		Ports:             req.Ports,
		CPULimitCores:     req.CPULimitCores,
		MemoryLimitBytes:  req.MemoryLimitBytes,
		StorageLimitBytes: req.StorageLimitBytes,
		Env:               req.Env,
	}
}

type serverAPI struct {
	service  ServerService
	logger   *slog.Logger
	shutdown <-chan struct{}
}

func (a serverAPI) unavailable(w http.ResponseWriter) bool {
	if a.service == nil {
		writeJSON(w, http.StatusServiceUnavailable, errorResponse{Error: "service_unavailable"})
		return true
	}
	return false
}

func (a serverAPI) list(w http.ResponseWriter, r *http.Request) {
	if a.unavailable(w) {
		return
	}
	items, err := a.service.ListServers(r.Context())
	if err != nil {
		a.writeError(w, "list servers", err)
		return
	}
	if items == nil {
		items = []servers.Server{}
	}
	writeJSON(w, http.StatusOK, items)
}

func (a serverAPI) get(w http.ResponseWriter, r *http.Request) {
	if a.unavailable(w) {
		return
	}
	id, ok := parseIDParam(w, r, "id")
	if !ok {
		return
	}
	server, err := a.service.GetServer(r.Context(), id)
	if err != nil {
		a.writeError(w, "get server", err)
		return
	}
	writeJSON(w, http.StatusOK, server)
}

func (a serverAPI) create(w http.ResponseWriter, r *http.Request) {
	if a.unavailable(w) {
		return
	}
	req, ok := decodeServerRequest(w, r)
	if !ok {
		return
	}
	op, err := a.service.Create(r.Context(), req.input())
	if err != nil {
		a.writeError(w, "create server", err)
		return
	}
	writeJSON(w, http.StatusAccepted, op)
}

func (a serverAPI) update(w http.ResponseWriter, r *http.Request) {
	if a.unavailable(w) {
		return
	}
	id, ok := parseIDParam(w, r, "id")
	if !ok {
		return
	}
	req, ok := decodeServerRequest(w, r)
	if !ok {
		return
	}
	server, err := a.service.Update(r.Context(), id, req.input())
	if err != nil {
		a.writeError(w, "update server", err)
		return
	}
	writeJSON(w, http.StatusOK, server)
}

func (a serverAPI) delete(w http.ResponseWriter, r *http.Request) {
	if a.unavailable(w) {
		return
	}
	id, ok := parseIDParam(w, r, "id")
	if !ok {
		return
	}
	var deleteVolume bool
	switch r.URL.Query().Get("deleteVolume") {
	case "true":
		deleteVolume = true
	case "false":
		deleteVolume = false
	default:
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid_request"})
		return
	}
	confirm := r.URL.Query().Get("confirm")
	if confirm == "" {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid_request"})
		return
	}
	op, err := a.service.Delete(r.Context(), id, deleteVolume, confirm)
	if err != nil {
		a.writeError(w, "delete server", err)
		return
	}
	writeJSON(w, http.StatusAccepted, op)
}

func (a serverAPI) start(w http.ResponseWriter, r *http.Request) {
	if a.unavailable(w) {
		return
	}
	a.action(w, r, "start server", a.service.Start)
}

func (a serverAPI) stop(w http.ResponseWriter, r *http.Request) {
	if a.unavailable(w) {
		return
	}
	a.action(w, r, "stop server", a.service.Stop)
}

func (a serverAPI) restart(w http.ResponseWriter, r *http.Request) {
	if a.unavailable(w) {
		return
	}
	a.action(w, r, "restart server", a.service.Restart)
}

func (a serverAPI) action(
	w http.ResponseWriter,
	r *http.Request,
	label string,
	call func(context.Context, int64) (servers.Operation, error),
) {
	if a.unavailable(w) {
		return
	}
	id, ok := parseIDParam(w, r, "id")
	if !ok {
		return
	}
	op, err := call(r.Context(), id)
	if err != nil {
		a.writeError(w, label, err)
		return
	}
	writeJSON(w, http.StatusAccepted, op)
}

func (a serverAPI) operation(w http.ResponseWriter, r *http.Request) {
	if a.unavailable(w) {
		return
	}
	id, ok := parseIDParam(w, r, "id")
	if !ok {
		return
	}
	op, err := a.service.GetOperation(id)
	if err != nil {
		a.writeError(w, "get operation", err)
		return
	}
	writeJSON(w, http.StatusOK, op)
}

func (a serverAPI) writeError(w http.ResponseWriter, action string, err error) {
	code := servers.ErrorCode(err)
	status := statusForServerError(code)
	if status >= 500 && a.logger != nil {
		a.logger.Warn(action+" failed", "error_code", code, "error", err)
	}
	writeJSON(w, status, errorResponse{Error: code})
}

func statusForServerError(code string) int {
	switch code {
	case "invalid_name", "invalid_type", "invalid_version", "invalid_ports",
		"invalid_limits", "invalid_env", "reserved_env", "eula_required",
		"name_confirmation_mismatch", "config_required", "invalid_request",
		"invalid_command", "invalid_moderation", "invalid_file_request",
		"symlink_not_allowed":
		return http.StatusBadRequest
	case "player_unknown", "binary_file":
		return http.StatusUnprocessableEntity
	case "file_too_large":
		return http.StatusRequestEntityTooLarge
	case "not_found", "container_not_found", "operation_not_found", "file_not_found":
		return http.StatusNotFound
	case "name_taken", "port_in_use", "server_running", "server_not_running",
		"insufficient_capacity", "operation_in_progress", "not_owned",
		"console_unavailable", "file_changed":
		return http.StatusConflict
	case "docker_unavailable":
		return http.StatusServiceUnavailable
	case "docker_error":
		return http.StatusBadGateway
	default:
		return http.StatusInternalServerError
	}
}

func parseIDParam(w http.ResponseWriter, r *http.Request, name string) (int64, bool) {
	id, err := strconv.ParseInt(chi.URLParam(r, name), 10, 64)
	if err != nil || id <= 0 {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid_request"})
		return 0, false
	}
	return id, true
}

func decodeServerRequest(w http.ResponseWriter, r *http.Request) (serverRequest, bool) {
	r.Body = http.MaxBytesReader(w, r.Body, maxServerBodyBytes)
	var req serverRequest
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid_request"})
		return serverRequest{}, false
	}
	return req, true
}
