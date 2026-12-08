package core

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/netip"
	"strconv"
	"strings"
	"time"
)

// IntentClass is the declared blast radius of one Intent. The kernel refuses to
// dispatch an Intent whose class the scope does not allow, so the class is an
// authorization input, not a hint.
type IntentClass string

const (
	// IntentClassInfo is read-only reconnaissance: it may observe but not
	// change target state.
	IntentClassInfo IntentClass = "info"
	// IntentClassExploit changes target state to prove a weakness.
	IntentClassExploit IntentClass = "exploit"
	// IntentClassDestructive is an action that can damage availability or data.
	// The minimal closed loop has no approval workflow, so it is always denied.
	IntentClassDestructive IntentClass = "destructive"
)

// Valid reports whether the class is one of the three declared classes.
func (c IntentClass) Valid() bool {
	switch c {
	case IntentClassInfo, IntentClassExploit, IntentClassDestructive:
		return true
	default:
		return false
	}
}

// Scope deny reasons. They are stable strings because they are persisted in
// intent.denied records and consumed by operators and assertions.
const (
	ScopeReasonNoManifest          = "no_scope_manifest"
	ScopeReasonInvalidTarget       = "invalid_target"
	ScopeReasonOutOfScope          = "out_of_scope"
	ScopeReasonExcluded            = "excluded"
	ScopeReasonPortNotAllowed      = "port_not_allowed"
	ScopeReasonClassRequired       = "class_required"
	ScopeReasonClassNotAllowed     = "class_not_allowed"
	ScopeReasonOutsideWindow       = "outside_window"
	ScopeReasonApprovalUnsupported = "approval_unsupported"
)

// ScopeManifest is the signed, immutable authorization envelope of one Run. It
// is declared before the Run exists and is persisted in the manifest, so every
// denial can cite the exact envelope that produced it.
type ScopeManifest struct {
	ID               string        `json:"id"`
	Customer         string        `json:"customer,omitempty"`
	Engagement       string        `json:"engagement,omitempty"`
	AuthorizationRef string        `json:"authorization_ref"`
	CIDRs            []string      `json:"cidrs,omitempty"`
	Domains          []string      `json:"domains,omitempty"`
	Ports            []int         `json:"ports,omitempty"`
	Exclusions       []string      `json:"exclusions,omitempty"`
	NotBefore        *time.Time    `json:"not_before,omitempty"`
	NotAfter         *time.Time    `json:"not_after,omitempty"`
	MaxRatePerMinute int           `json:"max_rate_per_minute,omitempty"`
	AllowedClasses   []IntentClass `json:"allowed_classes,omitempty"`
	DeniedTechniques []string      `json:"denied_techniques,omitempty"`
	DataHandling     string        `json:"data_handling,omitempty"`
}

// ScopeDecision is the gate's verdict for one Intent. A decision is always
// explicit: there is no "unknown means allow".
type ScopeDecision struct {
	Allow  bool   `json:"allow"`
	Reason string `json:"reason,omitempty"`
}

func scopeDeny(reason string) ScopeDecision {
	return ScopeDecision{Allow: false, Reason: reason}
}

// ScopeAllow is the only decision that may dispatch an Intent.
var ScopeAllow = ScopeDecision{Allow: true}

// Validate rejects a scope envelope that cannot be enforced. It deliberately
// does not check the validity window: an expired scope must still be readable
// when a historical Run is resumed or reported.
func (s *ScopeManifest) Validate() error {
	if s == nil {
		return nil
	}
	if strings.TrimSpace(s.ID) == "" {
		return fmt.Errorf("scope id is required")
	}
	// The authorization reference is the audit anchor: without it the Run
	// cannot answer "who approved this", so it is not optional.
	if strings.TrimSpace(s.AuthorizationRef) == "" {
		return fmt.Errorf("scope authorization_ref is required")
	}
	if len(s.CIDRs) == 0 && len(s.Domains) == 0 {
		return fmt.Errorf("scope requires at least one cidr or domain")
	}
	for _, cidr := range s.CIDRs {
		if _, err := netip.ParsePrefix(strings.TrimSpace(cidr)); err != nil {
			return fmt.Errorf("scope cidr %q is invalid: %w", cidr, err)
		}
	}
	for _, domain := range s.Domains {
		if err := validateScopeDomain(domain); err != nil {
			return err
		}
	}
	for _, exclusion := range s.Exclusions {
		if err := validateScopeExclusion(exclusion); err != nil {
			return err
		}
	}
	for _, port := range s.Ports {
		if port <= 0 || port > 65535 {
			return fmt.Errorf("scope port %d is out of range", port)
		}
	}
	if s.MaxRatePerMinute < 0 {
		return fmt.Errorf("scope max_rate_per_minute must not be negative")
	}
	for _, class := range s.AllowedClasses {
		if !class.Valid() {
			return fmt.Errorf("scope allowed class %q is unknown", class)
		}
	}
	if s.NotBefore != nil && s.NotAfter != nil && !s.NotAfter.After(*s.NotBefore) {
		return fmt.Errorf("scope window ends before it starts")
	}
	return nil
}

// CheckWindow reports whether now is inside the authorization window.
func (s *ScopeManifest) CheckWindow(now time.Time) error {
	if s == nil {
		return nil
	}
	now = now.UTC()
	if s.NotBefore != nil && now.Before(s.NotBefore.UTC()) {
		return fmt.Errorf("scope is not valid before %s", s.NotBefore.UTC().Format(time.RFC3339))
	}
	if s.NotAfter != nil && now.After(s.NotAfter.UTC()) {
		return fmt.Errorf("scope expired after %s", s.NotAfter.UTC().Format(time.RFC3339))
	}
	return nil
}

// Digest returns the SHA-256 of the canonical scope encoding. It is the value
// every denial cites, so a denial can be tied to one exact envelope.
func (s *ScopeManifest) Digest() (string, error) {
	if s == nil {
		return "", nil
	}
	data, err := CanonicalJSON(s)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}

// Check decides whether one Intent may be dispatched. An empty target means
// "the Run's own target"; the kernel resolves that to the bound addresses and
// requires every one of them to be in scope.
func (s *ScopeManifest) Check(target string, class IntentClass, now time.Time) ScopeDecision {
	if s == nil {
		return scopeDeny(ScopeReasonNoManifest)
	}
	if err := s.CheckWindow(now); err != nil {
		return scopeDeny(ScopeReasonOutsideWindow)
	}
	// A destructive action needs a human approval step that this closed loop
	// does not implement. Denying is the only safe answer.
	if class == IntentClassDestructive {
		return scopeDeny(ScopeReasonApprovalUnsupported)
	}
	if class != "" && !class.Valid() {
		return scopeDeny(ScopeReasonClassNotAllowed)
	}
	if len(s.AllowedClasses) > 0 {
		if class == "" {
			return scopeDeny(ScopeReasonClassRequired)
		}
		if !scopeContainsClass(s.AllowedClasses, class) {
			return scopeDeny(ScopeReasonClassNotAllowed)
		}
	}
	return s.CheckTarget(target)
}

// CheckTarget decides whether a destination is inside the declared envelope. It
// ignores the class and the validity window, so it can also be used at creation
// time when no clock-reading gate exists yet.
func (s *ScopeManifest) CheckTarget(target string) ScopeDecision {
	if s == nil {
		return scopeDeny(ScopeReasonNoManifest)
	}
	host, port, err := parseScopeTarget(target)
	if err != nil {
		return scopeDeny(ScopeReasonInvalidTarget)
	}
	if s.matchesAny(host, s.Exclusions) {
		return scopeDeny(ScopeReasonExcluded)
	}
	if !s.matchesAny(host, s.CIDRs) && !s.matchesAny(host, s.Domains) {
		return scopeDeny(ScopeReasonOutOfScope)
	}
	if port != 0 && len(s.Ports) > 0 && !scopeContainsPort(s.Ports, port) {
		return scopeDeny(ScopeReasonPortNotAllowed)
	}
	return ScopeAllow
}

// TargetsInScope requires every address to be inside the envelope. An empty
// list is out of scope: nothing authorized means nothing to do.
func (s *ScopeManifest) TargetsInScope(targets []string) ScopeDecision {
	if s == nil {
		return scopeDeny(ScopeReasonNoManifest)
	}
	if len(targets) == 0 {
		return scopeDeny(ScopeReasonOutOfScope)
	}
	for _, target := range targets {
		if decision := s.CheckTarget(target); !decision.Allow {
			return decision
		}
	}
	return ScopeAllow
}

func (s *ScopeManifest) matchesAny(host string, patterns []string) bool {
	for _, pattern := range patterns {
		if scopeMatches(host, pattern) {
			return true
		}
	}
	return false
}

func scopeContainsClass(classes []IntentClass, class IntentClass) bool {
	for _, candidate := range classes {
		if candidate == class {
			return true
		}
	}
	return false
}

func scopeContainsPort(ports []int, port int) bool {
	for _, candidate := range ports {
		if candidate == port {
			return true
		}
	}
	return false
}

func validateScopeDomain(domain string) error {
	value := strings.ToLower(strings.TrimSpace(domain))
	if value == "" {
		return fmt.Errorf("scope domain must not be empty")
	}
	if strings.ContainsAny(value, " /") {
		return fmt.Errorf("scope domain %q contains whitespace or a path", domain)
	}
	if strings.HasPrefix(value, ".") {
		return fmt.Errorf("scope domain %q must not start with a dot", domain)
	}
	return nil
}

func validateScopeExclusion(exclusion string) error {
	value := strings.TrimSpace(exclusion)
	if value == "" {
		return fmt.Errorf("scope exclusion must not be empty")
	}
	if _, err := netip.ParsePrefix(value); err == nil {
		return nil
	}
	return validateScopeDomain(value)
}

// parseScopeTarget extracts a host and optional port from an Intent target. It
// accepts bare hosts, host:port, and URLs, because a planner writes all three.
func parseScopeTarget(target string) (string, int, error) {
	value := strings.TrimSpace(target)
	if value == "" {
		return "", 0, fmt.Errorf("target is empty")
	}
	// Drop the scheme without net/url so the function stays total: a planner
	// may emit a half-formed URL and it must be a denial, not a panic.
	if index := strings.Index(value, "://"); index >= 0 {
		value = value[index+3:]
	}
	if cut := strings.IndexAny(value, "/?#"); cut >= 0 {
		value = value[:cut]
	}
	port := 0
	host := value
	if strings.HasPrefix(value, "[") {
		end := strings.Index(value, "]")
		if end < 0 {
			return "", 0, fmt.Errorf("target %q has an unterminated ipv6 literal", target)
		}
		host = value[1:end]
		rest := strings.TrimPrefix(value[end+1:], ":")
		if rest != "" {
			parsed, err := strconv.Atoi(rest)
			if err != nil {
				return "", 0, fmt.Errorf("target %q port is invalid", target)
			}
			port = parsed
		}
	} else if index := strings.LastIndex(value, ":"); index >= 0 && strings.Count(value, ":") == 1 {
		host = value[:index]
		parsed, err := strconv.Atoi(value[index+1:])
		if err != nil {
			return "", 0, fmt.Errorf("target %q port is invalid", target)
		}
		port = parsed
	}
	host = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
	if host == "" {
		return "", 0, fmt.Errorf("target %q has no host", target)
	}
	if port < 0 || port > 65535 {
		return "", 0, fmt.Errorf("target %q port is out of range", target)
	}
	if host == "localhost" {
		// The name is a fixed loopback alias; resolving it keeps an
		// authorization decision independent of the resolver in use.
		host = "127.0.0.1"
	}
	return host, port, nil
}

func scopeMatches(host, pattern string) bool {
	value := strings.TrimSpace(pattern)
	if value == "" {
		return false
	}
	if prefix, err := netip.ParsePrefix(value); err == nil {
		addr, err := netip.ParseAddr(host)
		if err != nil {
			return false
		}
		return prefix.Contains(addr)
	}
	domain := strings.TrimSuffix(strings.ToLower(value), ".")
	if domain == "" {
		return false
	}
	if host == domain {
		return true
	}
	return strings.HasSuffix(host, "."+domain)
}
