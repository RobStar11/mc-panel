package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/RobStar11/mc-panel/internal/servers"
)

const maxConsoleBodyBytes = 4 << 10

type consoleRequest struct {
	Command string `json:"command"`
}

type logEvent struct {
	Type string          `json:"type"`
	Data servers.LogLine `json:"data"`
}

func (a serverAPI) logs(w http.ResponseWriter, r *http.Request) {
	if a.unavailable(w) {
		return
	}
	id, ok := parseIDParam(w, r, "id")
	if !ok {
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "streaming_unsupported"})
		return
	}

	opts := servers.LogOptions{Search: r.URL.Query().Get("search")}
	if raw := r.URL.Query().Get("tail"); raw != "" {
		tail, err := strconv.Atoi(raw)
		if err != nil || tail < 1 || tail > servers.MaxLogTail {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid_request"})
			return
		}
		opts.Tail = tail
	}

	started := false
	ready := func() {
		headers := w.Header()
		headers.Set("Content-Type", "text/event-stream; charset=utf-8")
		headers.Set("Cache-Control", "no-cache")
		headers.Set("X-Accel-Buffering", "no")
		w.WriteHeader(http.StatusOK)
		flusher.Flush()
		started = true
	}
	streamCtx, cancel := context.WithCancel(r.Context())
	defer cancel()
	if a.shutdown != nil {
		go func() {
			select {
			case <-a.shutdown:
				cancel()
			case <-streamCtx.Done():
			}
		}()
	}
	err := a.service.StreamLogs(streamCtx, id, opts, ready, func(line servers.LogLine) error {
		return writeSSEEvent(w, flusher, logEvent{Type: "log", Data: line})
	})
	if err != nil {
		if !started {
			a.writeError(w, "stream logs", err)
			return
		}
		if r.Context().Err() == nil && a.logger != nil {
			a.logger.Debug("log stream ended", "server_id", id, "error_code", servers.ErrorCode(err))
		}
	}
}

func (a serverAPI) console(w http.ResponseWriter, r *http.Request) {
	if a.unavailable(w) {
		return
	}
	id, ok := parseIDParam(w, r, "id")
	if !ok {
		return
	}
	req, ok := decodeConsoleRequest(w, r)
	if !ok {
		return
	}
	if err := a.service.SendCommand(r.Context(), id, req.Command); err != nil {
		a.writeError(w, "send console command", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func decodeConsoleRequest(w http.ResponseWriter, r *http.Request) (consoleRequest, bool) {
	r.Body = http.MaxBytesReader(w, r.Body, maxConsoleBodyBytes)
	var req consoleRequest
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid_request"})
		return consoleRequest{}, false
	}
	return req, true
}
