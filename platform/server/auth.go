package server

import (
	"crypto/subtle"
	"errors"
	"net/http"
	"strings"

	platformstore "github.com/red-copilot/harness/platform/store"
)

type credential struct {
	token     []byte
	principal platformstore.Principal
}

func (s *Server) authenticate(r *http.Request) (platformstore.Principal, bool) {
	header := strings.TrimSpace(r.Header.Get("Authorization"))
	scheme, token, ok := strings.Cut(header, " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") || strings.TrimSpace(token) == "" {
		return platformstore.Principal{}, false
	}
	provided := []byte(strings.TrimSpace(token))
	for _, candidate := range s.credentials {
		if subtle.ConstantTimeCompare(provided, candidate.token) == 1 {
			return candidate.principal, true
		}
	}
	return platformstore.Principal{}, false
}

func validateCredential(token string, principal platformstore.Principal) error {
	if strings.TrimSpace(token) == "" {
		return errors.New("bearer token is required")
	}
	if err := principal.Validate(); err != nil {
		return err
	}
	return nil
}
