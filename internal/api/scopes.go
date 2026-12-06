package api

import (
	"net/http"

	"github.com/red-copilot/harness/internal/workbench/auth"
)

func requireScope(w http.ResponseWriter, r *http.Request, scope string) (auth.Principal, bool) {
	principal, ok := principalFromContext(r.Context())
	if !ok {
		writeErrorCode(w, http.StatusUnauthorized, "unauthorized", "authentication required")
		return auth.Principal{}, false
	}
	if !principal.Has(scope) {
		writeErrorCode(w, http.StatusForbidden, "forbidden", "required scope: "+scope)
		return auth.Principal{}, false
	}
	return principal, true
}

func writeMethodNotAllowed(w http.ResponseWriter, allow string) {
	w.Header().Set("Allow", allow)
	writeErrorCode(w, http.StatusMethodNotAllowed, "invalid_request", "method not allowed")
}
