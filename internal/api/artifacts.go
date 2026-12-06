package api

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/red-copilot/harness/core"
)

var maxArtifactBytes = core.DefaultRunPolicy().Evidence.MaxArtifactBytes

// handleArtifacts serves the artifact metadata list and content endpoints under
// /api/runs/{id}/artifacts[/{artifact_id}[/content]].
func (s *Server) handleArtifacts(w http.ResponseWriter, r *http.Request, runID string, parts []string) {
	ctx := r.Context()
	artifacts, err := s.store.ListArtifacts(ctx, runID)
	if err != nil {
		writeErrorCode(w, http.StatusInternalServerError, codeInternal, err.Error())
		return
	}
	if len(parts) == 1 {
		writeList(w, artifacts, "", false)
		return
	}
	artifactID := parts[1]
	var artifact *core.Artifact
	for i := range artifacts {
		if artifacts[i].ID == artifactID {
			artifact = &artifacts[i]
			break
		}
	}
	if artifact == nil {
		writeErrorCode(w, http.StatusNotFound, codeNotFound, "artifact not found in this run")
		return
	}
	if len(parts) == 2 {
		writeJSON(w, http.StatusOK, artifact)
		return
	}
	if len(parts) != 3 || parts[2] != "content" {
		writeErrorCode(w, http.StatusNotFound, codeNotFound, "unknown artifact resource")
		return
	}
	s.serveArtifactContent(w, r, artifact)
}

func (s *Server) serveArtifactContent(w http.ResponseWriter, r *http.Request, artifact *core.Artifact) {
	body, err := s.store.OpenArtifact(r.Context(), artifact.ID)
	if err != nil {
		writeErrorCode(w, http.StatusNotFound, codeNotFound, "artifact content not found")
		return
	}
	defer body.Close()
	data, err := io.ReadAll(io.LimitReader(body, maxArtifactBytes+1))
	if err != nil {
		writeErrorCode(w, http.StatusInternalServerError, codeInternal, err.Error())
		return
	}
	if int64(len(data)) > maxArtifactBytes {
		writeErrorCode(w, http.StatusRequestEntityTooLarge, codeInvalidRequest, "artifact exceeds the evidence size limit")
		return
	}
	sum := sha256.Sum256(data)
	digest := hex.EncodeToString(sum[:])
	if !strings.EqualFold(digest, artifact.SHA256) {
		if principal, ok := principalFromContext(r.Context()); ok {
			s.audit(r, principal, "evidence.download", artifact.RunID+"/"+artifact.ID, "failure", "artifact_corrupt")
		}
		writeErrorCode(w, http.StatusConflict, codeArtifactCorrupt, "artifact content does not match its recorded SHA-256")
		return
	}

	mediaType := safeMediaType(artifact.MediaType)
	inline := r.URL.Query().Get("inline") == "1" && inlineSafe(mediaType)
	disposition := "attachment"
	if inline {
		disposition = "inline"
	}
	name := safeDownloadName(artifact.Name, artifact.ID)
	w.Header().Set("Content-Type", mediaType)
	w.Header().Set("Content-Disposition", disposition+"; filename=\""+name+"\"")
	w.Header().Set("X-Content-SHA256", digest)
	w.Header().Set("ETag", `"sha256-`+digest+`"`)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "sandbox")
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	if principal, ok := principalFromContext(r.Context()); ok {
		s.audit(r, principal, "evidence.download", artifact.RunID+"/"+artifact.ID, "success", "")
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func safeMediaType(value string) string {
	cleaned := strings.TrimSpace(strings.ToLower(value))
	switch {
	case strings.HasPrefix(cleaned, "text/"),
		cleaned == "application/json",
		cleaned == "application/xml",
		cleaned == "image/png",
		cleaned == "image/jpeg",
		cleaned == "image/gif",
		cleaned == "image/webp",
		cleaned == "application/pdf":
		return cleaned
	default:
		return "application/octet-stream"
	}
}

func inlineSafe(mediaType string) bool {
	switch {
	case strings.HasPrefix(mediaType, "image/"),
		mediaType == "text/plain",
		mediaType == "application/json",
		mediaType == "application/xml":
		return true
	default:
		return false
	}
}

func safeDownloadName(name, fallback string) string {
	name = filepath.Base(strings.TrimSpace(name))
	if name == "" || name == "." || name == string(filepath.Separator) {
		return fallback
	}
	var b strings.Builder
	for _, r := range name {
		if r < 0x20 || r == 0x7f || r == '"' || r == '\\' {
			b.WriteByte('_')
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}
