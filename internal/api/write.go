package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strings"
)

const maxRequestBody = 64 << 10

type requestError struct{ message string }

func (e *requestError) Error() string { return e.message }

func decodeBody(w http.ResponseWriter, r *http.Request, dst any) error {
	if !strings.HasPrefix(strings.ToLower(r.Header.Get("Content-Type")), "application/json") {
		return &requestError{"write requests must use application/json"}
	}
	if r.Body == nil {
		return &requestError{"request body is required"}
	}
	limited := io.LimitReader(r.Body, maxRequestBody+1)
	data, err := io.ReadAll(limited)
	if err != nil {
		return &requestError{"read request body"}
	}
	if len(data) > maxRequestBody {
		return &requestError{"request body exceeds 64 KiB"}
	}
	decoder := json.NewDecoder(strings.NewReader(string(data)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dst); err != nil {
		return &requestError{fmt.Sprintf("invalid JSON: %v", err)}
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return &requestError{"request body must contain exactly one JSON object"}
	}
	return nil
}

func handleDecodeError(w http.ResponseWriter, err error) bool {
	if err == nil {
		return false
	}
	var reqErr *requestError
	if errors.As(err, &reqErr) {
		writeErrorCode(w, http.StatusBadRequest, codeInvalidRequest, reqErr.message)
		return true
	}
	writeErrorCode(w, http.StatusBadRequest, codeInvalidRequest, "invalid request body")
	return true
}

func requireJSONContentType(r *http.Request) bool {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	return err == nil && mediaType == "application/json"
}
