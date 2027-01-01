package httpapi

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/RobStar11/mc-panel/internal/servers"
)

const (
	maxTextBodyBytes   = 2 << 20
	maxUploadBodyBytes = servers.MaxUploadBytes + (1 << 20)
	uploadMemoryBytes  = 1 << 20
)

type writeTextRequest struct {
	Path    string `json:"path"`
	Content string `json:"content"`
	SHA256  string `json:"sha256"`
}

func (a serverAPI) listFiles(w http.ResponseWriter, r *http.Request) {
	if a.unavailable(w) {
		return
	}
	id, ok := parseIDParam(w, r, "id")
	if !ok {
		return
	}
	listing, err := a.service.ListFiles(r.Context(), id, r.URL.Query().Get("path"))
	if err != nil {
		a.writeError(w, "list server files", err)
		return
	}
	writeJSON(w, http.StatusOK, listing)
}

func (a serverAPI) readTextFile(w http.ResponseWriter, r *http.Request) {
	if a.unavailable(w) {
		return
	}
	id, ok := parseIDParam(w, r, "id")
	if !ok {
		return
	}
	text, err := a.service.ReadTextFile(r.Context(), id, r.URL.Query().Get("path"))
	if err != nil {
		a.writeError(w, "read server text file", err)
		return
	}
	writeJSON(w, http.StatusOK, text)
}

func (a serverAPI) writeTextFile(w http.ResponseWriter, r *http.Request) {
	if a.unavailable(w) {
		return
	}
	id, ok := parseIDParam(w, r, "id")
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxTextBodyBytes)
	var req writeTextRequest
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid_request"})
		return
	}
	if err := a.service.WriteTextFile(r.Context(), id, req.Path, req.Content, req.SHA256); err != nil {
		a.writeError(w, "write server text file", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a serverAPI) downloadFile(w http.ResponseWriter, r *http.Request) {
	if a.unavailable(w) {
		return
	}
	id, ok := parseIDParam(w, r, "id")
	if !ok {
		return
	}
	content, name, err := a.service.DownloadFile(r.Context(), id, r.URL.Query().Get("path"))
	if err != nil {
		a.writeError(w, "download server file", err)
		return
	}
	headers := w.Header()
	headers.Set("Content-Type", "application/octet-stream")
	headers.Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", name))
	headers.Set("Content-Length", fmt.Sprintf("%d", len(content)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(content)
}

func (a serverAPI) uploadFile(w http.ResponseWriter, r *http.Request) {
	if a.unavailable(w) {
		return
	}
	id, ok := parseIDParam(w, r, "id")
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxUploadBodyBytes)
	if err := r.ParseMultipartForm(uploadMemoryBytes); err != nil {
		status := http.StatusBadRequest
		code := "invalid_file_request"
		if strings.Contains(err.Error(), "too large") {
			status = http.StatusRequestEntityTooLarge
			code = "file_too_large"
		}
		writeJSON(w, status, errorResponse{Error: code})
		return
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid_file_request"})
		return
	}
	defer file.Close()
	content, err := io.ReadAll(io.LimitReader(file, servers.MaxUploadBytes+1))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid_file_request"})
		return
	}
	if int64(len(content)) > servers.MaxUploadBytes {
		writeJSON(w, http.StatusRequestEntityTooLarge, errorResponse{Error: "file_too_large"})
		return
	}
	dir := r.FormValue("path")
	if err := a.service.UploadFile(r.Context(), id, dir, header.Filename, content); err != nil {
		a.writeError(w, "upload server file", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
