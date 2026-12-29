package httpapi

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/RobStar11/mc-panel/internal/monitor"
)

// Dashboard is the dashboard state source used by the HTTP handlers.
type Dashboard interface {
	Snapshot() monitor.Snapshot
	Subscribe() (<-chan monitor.Event, monitor.Snapshot, func())
}

func dashboardSnapshotHandler(dashboard Dashboard) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if dashboard == nil {
			writeJSON(w, http.StatusServiceUnavailable, errorResponse{Error: "service_unavailable"})
			return
		}
		writeJSON(w, http.StatusOK, dashboard.Snapshot())
	}
}

func dashboardStreamHandler(dashboard Dashboard, shutdown <-chan struct{}, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if dashboard == nil {
			writeJSON(w, http.StatusServiceUnavailable, errorResponse{Error: "service_unavailable"})
			return
		}
		flusher, ok := w.(http.Flusher)
		if !ok {
			writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "streaming_unsupported"})
			return
		}

		events, snapshot, unsubscribe := dashboard.Subscribe()
		defer unsubscribe()

		headers := w.Header()
		headers.Set("Content-Type", "text/event-stream; charset=utf-8")
		headers.Set("Cache-Control", "no-cache")
		headers.Set("X-Accel-Buffering", "no")
		w.WriteHeader(http.StatusOK)
		if err := writeSSEEvent(w, flusher, monitor.Event{Type: monitor.EventSnapshot, Data: snapshot}); err != nil {
			return
		}

		for {
			select {
			case <-r.Context().Done():
				return
			case <-shutdown:
				return
			case event, ok := <-events:
				if !ok {
					return
				}
				if err := writeSSEEvent(w, flusher, event); err != nil {
					logger.Debug("dashboard stream write failed", "error", err)
					return
				}
			}
		}
	}
}

func writeSSEEvent(w http.ResponseWriter, flusher http.Flusher, event monitor.Event) error {
	payload, err := json.Marshal(event)
	if err != nil {
		return fmt.Errorf("marshal dashboard event: %w", err)
	}
	if _, err := fmt.Fprintf(w, "data: %s\n\n", payload); err != nil {
		return err
	}
	flusher.Flush()
	return nil
}
