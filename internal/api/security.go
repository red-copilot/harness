package api

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"net/http"
	"net/url"
	"strings"

	"github.com/red-copilot/harness/internal/workbench/auth"
)

type principalContextKey struct{}

func principalFromContext(ctx context.Context) (auth.Principal, bool) {
	principal, ok := ctx.Value(principalContextKey{}).(auth.Principal)
	return principal, ok
}

type authKind string

const (
	authNone   authKind = ""
	authBearer authKind = "bearer"
	authCookie authKind = "cookie"
)

func isWriteMethod(method string) bool {
	switch method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	default:
		return false
	}
}

func requestID() string {
	var data [16]byte
	if _, err := rand.Read(data[:]); err != nil {
		return ""
	}
	return base64.RawURLEncoding.EncodeToString(data[:])
}

func (s *Server) securityHeaders(w http.ResponseWriter) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Referrer-Policy", "no-referrer")
	if id := requestID(); id != "" {
		w.Header().Set("X-Request-ID", id)
	}
	if s.secure {
		w.Header().Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
	}
}

func (s *Server) security(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.securityHeaders(w)
		if !strings.HasPrefix(r.URL.Path, "/api/") {
			// The SPA shell and static assets are public; every API projection
			// behind them remains protected by the rules below.
			next.ServeHTTP(w, r)
			return
		}

		// A bearer/cookie exchange is the only endpoint reachable without an
		// existing session. Session deletion is also always safe: it only
		// expires the caller's cookies.
		sessionEndpoint := r.URL.Path == "/api/session" && (r.Method == http.MethodPost || r.Method == http.MethodDelete)
		sessionLogin := r.URL.Path == "/api/session" && r.Method == http.MethodPost
		if sessionLogin && !s.authLimiter.allow(peerKey(r)) {
			w.Header().Set("Retry-After", "60")
			writeErrorCode(w, http.StatusTooManyRequests, "rate_limited", "too many authentication attempts")
			return
		}
		if sessionLogin {
			if err := s.validateWriteOrigin(r); err != nil {
				writeErrorCode(w, http.StatusForbidden, "csrf_failed", err.Error())
				return
			}
		}
		if isWriteMethod(r.Method) && !sessionLogin && !s.writeLimiter.allow(peerKey(r)) {
			w.Header().Set("Retry-After", "60")
			writeErrorCode(w, http.StatusTooManyRequests, "rate_limited", "write rate limit exceeded")
			return
		}
		if !sessionLogin {
			if s.authenticator != nil {
				principal, kind, err := s.authenticateRequest(w, r)
				if err != nil {
					w.Header().Set("WWW-Authenticate", `Bearer realm="harness"`)
					writeErrorCode(w, http.StatusUnauthorized, "unauthorized", "authentication required")
					return
				}
				if isWriteMethod(r.Method) {
					if err := s.validateWriteOrigin(r); err != nil {
						writeErrorCode(w, http.StatusForbidden, "csrf_failed", err.Error())
						return
					}
					if kind == authCookie {
						if err := validateCSRF(r); err != nil {
							writeErrorCode(w, http.StatusForbidden, "csrf_failed", err.Error())
							return
						}
					}
				}
				r = r.WithContext(context.WithValue(r.Context(), principalContextKey{}, principal))
			} else if s.control == nil && r.Method != http.MethodGet {
				writeErrorCode(w, http.StatusMethodNotAllowed, "", "read-only API")
				return
			}
		}
		if s.control == nil && r.Method != http.MethodGet && !sessionEndpoint {
			writeErrorCode(w, http.StatusMethodNotAllowed, "", "read-only API")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) authenticateRequest(w http.ResponseWriter, r *http.Request) (auth.Principal, authKind, error) {
	if header := strings.TrimSpace(r.Header.Get("Authorization")); header != "" {
		scheme, token, ok := strings.Cut(header, " ")
		if !ok || !strings.EqualFold(scheme, "Bearer") || strings.TrimSpace(token) == "" {
			return auth.Principal{}, authNone, http.ErrNoCookie
		}
		principal, ok := s.authenticator.Authenticate(strings.TrimSpace(token))
		if !ok {
			return auth.Principal{}, authNone, http.ErrNoCookie
		}
		return principal, authBearer, nil
	}
	cookie, err := r.Cookie(auth.SessionCookie)
	if err != nil {
		return auth.Principal{}, authNone, err
	}
	principal, _, refreshed, err := s.sessions.Validate(cookie.Value)
	if err != nil {
		return auth.Principal{}, authNone, err
	}
	if refreshed != "" {
		http.SetCookie(w, &http.Cookie{
			Name: auth.SessionCookie, Value: refreshed, Path: "/", HttpOnly: true,
			Secure: s.secure, SameSite: http.SameSiteStrictMode, MaxAge: int((8 * 60 * 60)),
		})
	}
	return principal, authCookie, nil
}

func validateCSRF(r *http.Request) error {
	header := strings.TrimSpace(r.Header.Get("X-CSRF-Token"))
	cookie, err := r.Cookie(auth.CSRFCookie)
	if err != nil || header == "" || cookie.Value == "" {
		return &csrfError{"CSRF token is required"}
	}
	if subtle.ConstantTimeCompare([]byte(header), []byte(cookie.Value)) != 1 {
		return &csrfError{"CSRF token does not match"}
	}
	return nil
}

type csrfError struct{ message string }

func (e *csrfError) Error() string { return e.message }

func (s *Server) validateWriteOrigin(r *http.Request) error {
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" {
		return nil
	}
	if s.originAllowed(r, origin) {
		return nil
	}
	return &csrfError{"request origin is not allowed"}
}

func (s *Server) originAllowed(r *http.Request, origin string) bool {
	for _, allowed := range s.origins {
		if origin == allowed {
			return true
		}
	}
	parsed, err := url.Parse(origin)
	if err != nil || parsed.Host == "" {
		return false
	}
	scheme := "http"
	if s.secure || r.TLS != nil {
		scheme = "https"
	}
	return strings.EqualFold(parsed.Scheme, scheme) && strings.EqualFold(parsed.Host, r.Host)
}
