package api

import (
	"net/http"
	"strings"
	"time"

	"github.com/red-copilot/harness/internal/workbench/auth"
)

type sessionRequest struct {
	Token string `json:"token"`
}

type sessionResponse struct {
	Actor     string    `json:"actor"`
	Role      auth.Role `json:"role"`
	Scopes    []string  `json:"scopes"`
	CSRFToken string    `json:"csrf_token"`
	ExpiresAt string    `json:"expires_at"`
}

func (s *Server) handleSession(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodPost:
		s.login(w, r)
	case http.MethodDelete:
		s.logout(w, r)
	case http.MethodGet:
		principal, ok := principalFromContext(r.Context())
		if !ok {
			writeErrorCode(w, http.StatusUnauthorized, "unauthorized", "authentication required")
			return
		}
		writeJSON(w, http.StatusOK, sessionResponse{
			Actor: principal.Name, Role: principal.Role, Scopes: principal.Scope,
		})
	default:
		writeMethodNotAllowed(w, "GET, POST, DELETE")
	}
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	if !requireJSONContentType(r) {
		writeErrorCode(w, http.StatusBadRequest, codeInvalidRequest, "login must use application/json")
		return
	}
	var request sessionRequest
	if handleDecodeError(w, decodeBody(w, r, &request)) {
		return
	}
	if strings.TrimSpace(request.Token) == "" {
		writeErrorCode(w, http.StatusUnauthorized, "unauthorized", "token is required")
		return
	}
	principal, ok := s.authenticator.Authenticate(strings.TrimSpace(request.Token))
	if !ok {
		s.audit(r, auth.Principal{Name: "unknown"}, "session.login", "", "denied", "invalid token")
		writeErrorCode(w, http.StatusUnauthorized, "unauthorized", "invalid token")
		return
	}
	sessionCookie, csrfCookie, session, err := s.sessions.Issue(principal)
	if err != nil {
		writeErrorCode(w, http.StatusInternalServerError, codeInternal, "could not issue session")
		return
	}
	s.setSessionCookies(w, sessionCookie, csrfCookie, session.ExpiresAt)
	if err := s.auditStrict(r, principal, "session.login", "", "success", ""); err != nil {
		writeErrorCode(w, http.StatusInternalServerError, codeInternal, "audit write failed")
		return
	}
	writeJSON(w, http.StatusOK, sessionResponse{
		Actor: principal.Name, Role: principal.Role, Scopes: principal.Scope,
		CSRFToken: csrfCookie, ExpiresAt: session.ExpiresAt.UTC().Format(time.RFC3339),
	})
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	principal := auth.Principal{Name: "anonymous"}
	if value, ok := principalFromContext(r.Context()); ok {
		principal = value
	}
	s.clearSessionCookies(w)
	s.audit(r, principal, "session.logout", "", "success", "")
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) setSessionCookies(w http.ResponseWriter, sessionValue, csrfValue string, expires time.Time) {
	maxAge := int(time.Until(expires).Seconds())
	if maxAge < 0 {
		maxAge = 0
	}
	http.SetCookie(w, &http.Cookie{
		Name: auth.SessionCookie, Value: sessionValue, Path: "/", HttpOnly: true,
		Secure: s.secure, SameSite: http.SameSiteStrictMode, MaxAge: maxAge,
	})
	http.SetCookie(w, &http.Cookie{
		Name: auth.CSRFCookie, Value: csrfValue, Path: "/", HttpOnly: false,
		Secure: s.secure, SameSite: http.SameSiteStrictMode, MaxAge: maxAge,
	})
}

func (s *Server) clearSessionCookies(w http.ResponseWriter) {
	for _, cookie := range []http.Cookie{
		{Name: auth.SessionCookie, Path: "/", HttpOnly: true, Secure: s.secure, SameSite: http.SameSiteStrictMode, MaxAge: -1},
		{Name: auth.CSRFCookie, Path: "/", Secure: s.secure, SameSite: http.SameSiteStrictMode, MaxAge: -1},
	} {
		c := cookie
		http.SetCookie(w, &c)
	}
}
