// Package auth implements workbench token authentication, fixed role scopes,
// signed cookie sessions and CSRF nonces.
package auth

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// Scopes are the fixed permission atoms exposed to the API.
const (
	ScopeRunsRead    = "runs:read"
	ScopeRunsWrite   = "runs:write"
	ScopeTargetsRead = "targets:read"
	ScopeTargetWrite = "targets:write"
	ScopeHintsWrite  = "hints:write"
	ScopeReportsRead = "reports:read"
	ScopeAuditRead   = "audit:read"
	ScopeSettings    = "settings:write"
	ScopeRecovery    = "recovery:write"
)

// Role is one fixed scope collection.
type Role string

const (
	RoleViewer   Role = "viewer"
	RoleOperator Role = "operator"
	RoleAdmin    Role = "admin"
)

// Principal is the authenticated request identity.
type Principal struct {
	Name  string   `json:"actor"`
	Role  Role     `json:"role"`
	Scope []string `json:"scopes"`
}

// Has reports whether the principal owns a scope.
func (p Principal) Has(scope string) bool {
	for _, candidate := range p.Scope {
		if candidate == scope {
			return true
		}
	}
	return false
}

// ScopesForRole returns a fresh copy of the fixed role scopes.
func ScopesForRole(role Role) ([]string, bool) {
	viewer := []string{ScopeRunsRead, ScopeTargetsRead, ScopeReportsRead}
	switch role {
	case RoleViewer:
		return append([]string(nil), viewer...), true
	case RoleOperator:
		return append(viewer, ScopeRunsWrite, ScopeTargetWrite, ScopeHintsWrite), true
	case RoleAdmin:
		return append(viewer, ScopeRunsWrite, ScopeTargetWrite, ScopeHintsWrite, ScopeAuditRead, ScopeSettings, ScopeRecovery), true
	default:
		return nil, false
	}
}

type operatorFile struct {
	Operators []operator `yaml:"operators"`
}

type operator struct {
	Name        string `yaml:"name"`
	Role        Role   `yaml:"role"`
	TokenSHA256 string `yaml:"token_sha256"`
}

type credential struct {
	name string
	role Role
	hash [32]byte
}

// Authenticator compares SHA-256 token digests in constant time.
type Authenticator struct {
	credentials []credential
}

// LoadTokenFile reads a 0600 strict YAML token file. Plaintext token fields are
// unknown and therefore fail closed.
func LoadTokenFile(path string) (*Authenticator, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, fmt.Errorf("inspect auth token file: %w", err)
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("auth token file must be a regular file")
	}
	if info.Mode().Perm()&0o077 != 0 {
		return nil, errors.New("auth token file must not be accessible by group or other")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read auth token file: %w", err)
	}
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	var file operatorFile
	if err := decoder.Decode(&file); err != nil {
		return nil, fmt.Errorf("decode auth token file: %w", err)
	}
	if len(file.Operators) == 0 {
		return nil, errors.New("auth token file has no operators")
	}
	auth := &Authenticator{}
	seen := map[string]struct{}{}
	for _, entry := range file.Operators {
		entry.Name = strings.TrimSpace(entry.Name)
		if entry.Name == "" {
			return nil, errors.New("operator name is required")
		}
		if _, ok := seen[entry.Name]; ok {
			return nil, fmt.Errorf("duplicate operator %q", entry.Name)
		}
		seen[entry.Name] = struct{}{}
		if _, ok := ScopesForRole(entry.Role); !ok {
			return nil, fmt.Errorf("operator %q has unsupported role %q", entry.Name, entry.Role)
		}
		digest := strings.ToLower(strings.TrimSpace(entry.TokenSHA256))
		raw, err := hex.DecodeString(digest)
		if err != nil || len(raw) != 32 {
			return nil, fmt.Errorf("operator %q token_sha256 must be 64 hex characters", entry.Name)
		}
		var sum [32]byte
		copy(sum[:], raw)
		auth.credentials = append(auth.credentials, credential{name: entry.Name, role: entry.Role, hash: sum})
	}
	return auth, nil
}

// NewFromTokens builds a local-development authenticator. Non-empty API and
// viewer tokens get admin and viewer roles respectively; a bearer token is
// never copied into audit state.
func NewFromTokens(apiToken, viewerToken string) (*Authenticator, error) {
	auth := &Authenticator{}
	add := func(name string, role Role, token string) error {
		token = strings.TrimSpace(token)
		if token == "" {
			return nil
		}
		if len(token) < 16 {
			return fmt.Errorf("%s token must contain at least 16 characters", name)
		}
		auth.credentials = append(auth.credentials, credential{name: name, role: role, hash: sha256.Sum256([]byte(token))})
		return nil
	}
	if err := add("api", RoleAdmin, apiToken); err != nil {
		return nil, err
	}
	if err := add("viewer", RoleViewer, viewerToken); err != nil {
		return nil, err
	}
	if len(auth.credentials) == 0 {
		return nil, errors.New("at least one auth token is required")
	}
	return auth, nil
}

// Authenticate returns the matching principal without retaining the token.
func (a *Authenticator) Authenticate(token string) (Principal, bool) {
	if a == nil || token == "" {
		return Principal{}, false
	}
	sum := sha256.Sum256([]byte(token))
	matched := -1
	for i := range a.credentials {
		if subtle.ConstantTimeCompare(sum[:], a.credentials[i].hash[:]) == 1 {
			matched = i
		}
	}
	if matched < 0 {
		return Principal{}, false
	}
	entry := a.credentials[matched]
	scopes, _ := ScopesForRole(entry.role)
	return Principal{Name: entry.name, Role: entry.role, Scope: scopes}, true
}

const (
	SessionCookie = "harness_session"
	CSRFCookie    = "harness_csrf"
)

// Session is the public session projection.
type Session struct {
	Principal
	IssuedAt  time.Time `json:"issued_at"`
	ExpiresAt time.Time `json:"expires_at"`
	IdleUntil time.Time `json:"idle_until"`
	CSRFToken string    `json:"csrf_token"`
}

type claims struct {
	Subject   string `json:"sub"`
	Role      Role   `json:"role"`
	IssuedAt  int64  `json:"iat"`
	ExpiresAt int64  `json:"exp"`
	IdleUntil int64  `json:"idle"`
}

// SessionManager signs cookie sessions with a process-local key.
type SessionManager struct {
	key    []byte
	ttl    time.Duration
	idle   time.Duration
	now    func() time.Time
	secure bool
}

// NewSessionManager creates a manager. The key lasts only for this process.
func NewSessionManager(ttl, idle time.Duration, secure bool) (*SessionManager, error) {
	if ttl <= 0 {
		ttl = 8 * time.Hour
	}
	if idle <= 0 {
		idle = 30 * time.Minute
	}
	if idle > ttl {
		idle = ttl
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, fmt.Errorf("generate session key: %w", err)
	}
	return &SessionManager{key: key, ttl: ttl, idle: idle, now: func() time.Time { return time.Now().UTC() }, secure: secure}, nil
}

// WithClock is used by tests.
func (m *SessionManager) WithClock(now func() time.Time) *SessionManager {
	m.now = now
	return m
}

// Secure reports whether cookies require TLS.
func (m *SessionManager) Secure() bool { return m.secure }

// Issue creates signed session and CSRF cookie values.
func (m *SessionManager) Issue(principal Principal) (sessionCookie, csrfCookie string, session Session, err error) {
	now := m.now().UTC()
	expires := now.Add(m.ttl)
	idle := now.Add(m.idle)
	payload, err := json.Marshal(claims{
		Subject: principal.Name, Role: principal.Role,
		IssuedAt: now.Unix(), ExpiresAt: expires.Unix(), IdleUntil: idle.Unix(),
	})
	if err != nil {
		return "", "", Session{}, err
	}
	signature := m.sign(payload)
	sessionCookie = base64.RawURLEncoding.EncodeToString(payload) + "." + base64.RawURLEncoding.EncodeToString(signature)
	csrfBytes := make([]byte, 32)
	if _, err := rand.Read(csrfBytes); err != nil {
		return "", "", Session{}, fmt.Errorf("generate CSRF token: %w", err)
	}
	csrfCookie = base64.RawURLEncoding.EncodeToString(csrfBytes)
	session = Session{Principal: principal, IssuedAt: now, ExpiresAt: expires, IdleUntil: idle, CSRFToken: csrfCookie}
	return sessionCookie, csrfCookie, session, nil
}

// Validate verifies a signed session cookie and applies absolute and idle
// expiry. It returns a refreshed session cookie as well.
func (m *SessionManager) Validate(value string) (Principal, Session, string, error) {
	parts := strings.Split(value, ".")
	if len(parts) != 2 {
		return Principal{}, Session{}, "", errors.New("malformed session cookie")
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return Principal{}, Session{}, "", errors.New("malformed session payload")
	}
	signature, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return Principal{}, Session{}, "", errors.New("malformed session signature")
	}
	if subtle.ConstantTimeCompare(signature, m.sign(payload)) != 1 {
		return Principal{}, Session{}, "", errors.New("invalid session signature")
	}
	var c claims
	if err := json.Unmarshal(payload, &c); err != nil {
		return Principal{}, Session{}, "", errors.New("invalid session payload")
	}
	now := m.now().UTC()
	if now.Unix() >= c.ExpiresAt || now.Unix() >= c.IdleUntil {
		return Principal{}, Session{}, "", errors.New("session expired")
	}
	scopes, ok := ScopesForRole(c.Role)
	if !ok || c.Subject == "" {
		return Principal{}, Session{}, "", errors.New("invalid session principal")
	}
	principal := Principal{Name: c.Subject, Role: c.Role, Scope: scopes}
	// Renew the idle window while preserving the absolute expiry.
	c.IdleUntil = min(c.ExpiresAt, now.Add(m.idle).Unix())
	renewed, err := json.Marshal(c)
	if err != nil {
		return Principal{}, Session{}, "", err
	}
	refreshed := base64.RawURLEncoding.EncodeToString(renewed) + "." + base64.RawURLEncoding.EncodeToString(m.sign(renewed))
	session := Session{
		Principal: principal, IssuedAt: time.Unix(c.IssuedAt, 0).UTC(),
		ExpiresAt: time.Unix(c.ExpiresAt, 0).UTC(), IdleUntil: time.Unix(c.IdleUntil, 0).UTC(),
	}
	return principal, session, refreshed, nil
}

func (m *SessionManager) sign(payload []byte) []byte {
	mac := hmac.New(sha256.New, m.key)
	_, _ = mac.Write(payload)
	return mac.Sum(nil)
}
