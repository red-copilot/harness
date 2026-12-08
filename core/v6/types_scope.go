package v6

import (
	"fmt"
	"net/netip"
	"strconv"
	"strings"
	"time"
)

// Scope deny reasons are stable protocol-facing values. They intentionally do
// not identify which address, domain, port or exclusion caused the decision.
const (
	ScopeReasonInvalid               = "scope_invalid"
	ScopeReasonAuthorizationRequired = "scope_authorization_ref_required"
	ScopeReasonNotConfigured         = "scope_not_configured"
	ScopeReasonTargetDenied          = "scope_target_denied"
	ScopeReasonWindowNotStarted      = "scope_window_not_started"
	ScopeReasonWindowExpired         = "scope_window_expired"
)

// ScopeManifest is the immutable authorization envelope bound to a Project at
// creation. It is a declaration checked by the server; it is not a network ACL.
//
// TODO(R2b): container isolation and egress proxying are intentionally not
// implemented here. This gate binds declarations; it does not enforce traffic.
type ScopeManifest struct {
	ID               string     `json:"id"`
	AuthorizationRef string     `json:"authorization_ref"`
	Customer         string     `json:"customer,omitempty"`
	Engagement       string     `json:"engagement,omitempty"`
	CIDRs            []string   `json:"cidrs,omitempty"`
	Domains          []string   `json:"domains,omitempty"`
	Ports            []int      `json:"ports,omitempty"`
	Exclusions       []string   `json:"exclusions,omitempty"`
	NotBefore        *time.Time `json:"not_before,omitempty"`
	NotAfter         *time.Time `json:"not_after,omitempty"`
}

// ScopeDenial is a non-leaking scope decision. Its Error value is one of the
// stable ScopeReason constants.
type ScopeDenial struct {
	Reason string
}

// Error returns the stable deny reason.
func (d *ScopeDenial) Error() string {
	if d == nil || strings.TrimSpace(d.Reason) == "" {
		return ScopeReasonTargetDenied
	}
	return d.Reason
}

func scopeDeny(reason string) error {
	return &ScopeDenial{Reason: reason}
}

// Validate rejects a scope envelope that cannot be enforced. It deliberately
// does not require the authorization window to contain the current time:
// future windows must be storable, and historical scopes must replay after
// expiry. Check performs the time-sensitive decision.
func (s *ScopeManifest) Validate() error {
	if s == nil {
		return nil
	}
	if strings.TrimSpace(s.ID) == "" {
		return fmt.Errorf("scope id is required")
	}
	if strings.TrimSpace(s.AuthorizationRef) == "" {
		return fmt.Errorf("scope authorization_ref is required")
	}
	if len(s.CIDRs) == 0 && len(s.Domains) == 0 {
		return fmt.Errorf("scope requires at least one cidr or domain")
	}
	for i, cidr := range s.CIDRs {
		if _, err := netip.ParsePrefix(strings.TrimSpace(cidr)); err != nil {
			return fmt.Errorf("scope cidrs[%d] is invalid: %w", i, err)
		}
	}
	for i, domain := range s.Domains {
		if err := validateScopeDomain(domain, true); err != nil {
			return fmt.Errorf("scope domains[%d]: %w", i, err)
		}
	}
	for i, exclusion := range s.Exclusions {
		if err := validateScopeExclusion(exclusion); err != nil {
			return fmt.Errorf("scope exclusions[%d]: %w", i, err)
		}
	}
	for i, port := range s.Ports {
		if port < 0 || port > 65535 {
			return fmt.Errorf("scope ports[%d] is out of range", i)
		}
	}
	if s.NotBefore != nil && s.NotAfter != nil && !s.NotAfter.After(*s.NotBefore) {
		return fmt.Errorf("scope window ends before it starts")
	}
	return nil
}

// Check decides whether the target's concrete addresses are allowed at now.
// It validates the envelope on every call so a caller cannot bypass shape
// validation by using the decision method directly.
func (s *ScopeManifest) Check(target Target, now time.Time) error {
	if s == nil {
		return scopeDeny(ScopeReasonNotConfigured)
	}
	if err := s.Validate(); err != nil {
		return scopeDeny(ScopeReasonInvalid)
	}
	now = now.UTC().Round(0)
	if s.NotBefore != nil && now.Before(s.NotBefore.UTC().Round(0)) {
		return scopeDeny(ScopeReasonWindowNotStarted)
	}
	if s.NotAfter != nil && !now.Before(s.NotAfter.UTC().Round(0)) {
		return scopeDeny(ScopeReasonWindowExpired)
	}
	return s.CheckTarget(target)
}

// CheckTarget decides whether every concrete target address is inside the
// declared host/port envelope. It intentionally ignores the validity window so
// Project replay can validate historical envelopes without turning expiry into
// corruption.
func (s *ScopeManifest) CheckTarget(target Target) error {
	if s == nil {
		return scopeDeny(ScopeReasonNotConfigured)
	}
	if err := s.Validate(); err != nil {
		return scopeDeny(ScopeReasonInvalid)
	}
	if len(target.Addresses) == 0 {
		return scopeDeny(ScopeReasonTargetDenied)
	}
	for _, address := range target.Addresses {
		host, port, err := parseTargetAddress(address)
		if err != nil {
			return scopeDeny(ScopeReasonTargetDenied)
		}
		if s.matchesAny(host, s.Exclusions) {
			return scopeDeny(ScopeReasonTargetDenied)
		}
		if !s.matchesAny(host, s.CIDRs) && !s.matchesAny(host, s.Domains) {
			return scopeDeny(ScopeReasonTargetDenied)
		}
		if port != 0 && len(s.Ports) > 0 && !scopeAllowsPort(s.Ports, port) {
			return scopeDeny(ScopeReasonTargetDenied)
		}
	}
	return nil
}

// ValidateTargetAddresses checks the concrete binding syntax used by Target.
// Addresses are host or host:port values; schemes, paths and userinfo are not
// part of the declaration.
func ValidateTargetAddresses(addresses []string) error {
	for i, address := range addresses {
		if _, _, err := parseTargetAddress(address); err != nil {
			return fmt.Errorf("target.addresses[%d] is invalid: %w", i, err)
		}
	}
	return nil
}

func (s *ScopeManifest) matchesAny(host string, patterns []string) bool {
	for _, pattern := range patterns {
		if scopeMatches(host, pattern) {
			return true
		}
	}
	return false
}

func scopeAllowsPort(ports []int, port int) bool {
	for _, candidate := range ports {
		if candidate == 0 || candidate == port {
			return true
		}
	}
	return false
}

func validateScopeDomain(domain string, wildcard bool) error {
	value := strings.ToLower(strings.TrimSpace(domain))
	if value == "" {
		return fmt.Errorf("scope domain must not be empty")
	}
	if strings.ContainsAny(value, " /\\") {
		return fmt.Errorf("scope domain %q contains whitespace, a path or a backslash", domain)
	}
	if strings.HasPrefix(value, ".") || strings.HasSuffix(value, ".") {
		return fmt.Errorf("scope domain %q must not start or end with a dot", domain)
	}
	if strings.HasPrefix(value, "*.") {
		if !wildcard {
			return fmt.Errorf("scope domain %q cannot use a wildcard here", domain)
		}
		value = strings.TrimPrefix(value, "*.")
	} else if strings.Contains(value, "*") {
		return fmt.Errorf("scope domain %q has an unsupported wildcard", domain)
	}
	if value == "" {
		return fmt.Errorf("scope domain wildcard has no suffix")
	}
	return validateHostname(value)
}

func validateScopeExclusion(exclusion string) error {
	value := strings.TrimSpace(exclusion)
	if value == "" {
		return fmt.Errorf("scope exclusion must not be empty")
	}
	if _, err := netip.ParsePrefix(value); err == nil {
		return nil
	}
	if _, err := netip.ParseAddr(value); err == nil {
		return nil
	}
	return validateScopeDomain(value, true)
}

func validateHostname(value string) error {
	if len(value) > 253 {
		return fmt.Errorf("scope hostname is too long")
	}
	for _, label := range strings.Split(value, ".") {
		if label == "" || len(label) > 63 {
			return fmt.Errorf("scope hostname %q has an invalid label", value)
		}
		if label[0] == '-' || label[len(label)-1] == '-' {
			return fmt.Errorf("scope hostname %q has a label with a leading or trailing hyphen", value)
		}
		for _, ch := range label {
			if (ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') || ch == '-' {
				continue
			}
			return fmt.Errorf("scope hostname %q contains an invalid character", value)
		}
	}
	return nil
}

func parseTargetAddress(address string) (string, int, error) {
	value := strings.TrimSpace(address)
	if value == "" {
		return "", 0, fmt.Errorf("target address is empty")
	}
	host := value
	port := 0
	switch {
	case strings.HasPrefix(value, "["):
		end := strings.Index(value, "]")
		if end < 0 {
			return "", 0, fmt.Errorf("target address has an unterminated ipv6 literal")
		}
		host = value[1:end]
		rest := value[end+1:]
		if rest != "" {
			if !strings.HasPrefix(rest, ":") || len(rest) == 1 {
				return "", 0, fmt.Errorf("target address has an invalid port")
			}
			parsed, err := strconv.Atoi(rest[1:])
			if err != nil {
				return "", 0, fmt.Errorf("target address has an invalid port")
			}
			port = parsed
		}
	default:
		if addr, err := netip.ParseAddr(value); err == nil {
			host = addr.String()
			break
		}
		if strings.Contains(value, ":") {
			if strings.Count(value, ":") != 1 {
				return "", 0, fmt.Errorf("target address has an invalid host or port")
			}
			index := strings.LastIndex(value, ":")
			host = value[:index]
			if host == "" || index == len(value)-1 {
				return "", 0, fmt.Errorf("target address has an invalid host or port")
			}
			parsed, err := strconv.Atoi(value[index+1:])
			if err != nil {
				return "", 0, fmt.Errorf("target address has an invalid port")
			}
			port = parsed
		}
	}
	host = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
	if host == "" {
		return "", 0, fmt.Errorf("target address has no host")
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		host = addr.String()
	} else if err := validateHostname(host); err != nil {
		return "", 0, fmt.Errorf("target address has an invalid host: %w", err)
	}
	if port < 0 || port > 65535 {
		return "", 0, fmt.Errorf("target address port is out of range")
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
		return err == nil && prefix.Contains(addr)
	}
	if addr, err := netip.ParseAddr(value); err == nil {
		return host == addr.String()
	}
	domain := strings.ToLower(strings.TrimSuffix(value, "."))
	if strings.HasPrefix(domain, "*.") {
		suffix := strings.TrimPrefix(domain, "*.")
		return suffix != "" && strings.HasSuffix(host, "."+suffix)
	}
	return host == domain
}
