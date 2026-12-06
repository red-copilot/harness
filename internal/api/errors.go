package api

import (
	"encoding/json"
	"net/http"
	"strconv"
)

// Error codes used by the read-only API. They mirror the workbench API design
// so a future control plane can add write errors without changing the shape.
const (
	codeInvalidRequest  = "invalid_request"
	codeNotFound        = "not_found"
	codeArtifactCorrupt = "artifact_corrupt"
	codeInternal        = "internal"
)

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

// writeError keeps the historical {"error": "..."} body and adds a stable code.
func writeError(w http.ResponseWriter, status int, message string) {
	writeErrorCode(w, status, "", message)
}

func writeErrorCode(w http.ResponseWriter, status int, code, message string) {
	body := map[string]any{"error": message}
	if code != "" {
		body["code"] = code
	}
	writeJSON(w, status, body)
}

func parseLimit(raw string, fallback, ceiling int) (int, bool) {
	if raw == "" {
		return fallback, true
	}
	value, err := strconv.Atoi(raw)
	if err != nil || value <= 0 || value > ceiling {
		return 0, false
	}
	return value, true
}
