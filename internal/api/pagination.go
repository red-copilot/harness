package api

import (
	"net/http"
	"strconv"
)

// writeList writes a JSON array and exposes keyset pagination through headers so
// the historical array response shape stays compatible with existing clients.
func writeList(w http.ResponseWriter, items any, next string, hasMore bool) {
	w.Header().Set("X-Has-More", strconv.FormatBool(hasMore))
	if next != "" {
		w.Header().Set("X-Next-Cursor", next)
	}
	writeJSON(w, http.StatusOK, items)
}
