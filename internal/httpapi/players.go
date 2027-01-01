package httpapi

import (
	"encoding/json"
	"net/http"

	"github.com/RobStar11/mc-panel/internal/servers"
)

type moderationRequest struct {
	Action string `json:"action"`
	Target string `json:"target"`
	Reason string `json:"reason"`
}

func (a serverAPI) players(w http.ResponseWriter, r *http.Request) {
	if a.unavailable(w) {
		return
	}
	id, ok := parseIDParam(w, r, "id")
	if !ok {
		return
	}
	players, err := a.service.GetPlayers(r.Context(), id)
	if err != nil {
		a.writeError(w, "get players", err)
		return
	}
	writeJSON(w, http.StatusOK, players)
}

func (a serverAPI) moderation(w http.ResponseWriter, r *http.Request) {
	if a.unavailable(w) {
		return
	}
	id, ok := parseIDParam(w, r, "id")
	if !ok {
		return
	}
	req, ok := decodeModerationRequest(w, r)
	if !ok {
		return
	}
	input := servers.ModerationInput{
		Action: req.Action,
		Target: req.Target,
		Reason: req.Reason,
	}
	if err := a.service.Moderate(r.Context(), id, input); err != nil {
		a.writeError(w, "moderate player", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func decodeModerationRequest(w http.ResponseWriter, r *http.Request) (moderationRequest, bool) {
	r.Body = http.MaxBytesReader(w, r.Body, maxConsoleBodyBytes)
	var req moderationRequest
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid_request"})
		return moderationRequest{}, false
	}
	return req, true
}
