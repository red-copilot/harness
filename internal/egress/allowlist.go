// Package egress enforces an outbound destination allowlist for sandboxed
// agents. It is default-deny: a destination the operator did not name is
// refused, and the refusal is audited.
package egress

import (
	"errors"
	"fmt"
	"net/netip"
	"strconv"
	"strings"
)

// Rule authorizes one destination pattern. Exactly one of Domain or Prefix is
// set. AnyPort allows every port for that pattern.
type Rule struct {
	Domain  string
	Prefix  netip.Prefix
	Port    int
	AnyPort bool
}

// Allowlist is an immutable set of destination rules.
type Allowlist struct {
	rules []Rule
}

// ParseAllowlist accepts "host:port", "host:*", "cidr:port" and "cidr:*".
// A bare host with no port is rejected: "allow api.example.com" would silently
// authorize every port on it.
func ParseAllowlist(entries []string) (*Allowlist, error) {
	rules := make([]Rule, 0, len(entries))
	for _, entry := range entries {
		rule, err := parseRule(entry)
		if err != nil {
			return nil, err
		}
		rules = append(rules, rule)
	}
	if len(rules) == 0 {
		return nil, errors.New("egress allowlist is empty")
	}
	return &Allowlist{rules: rules}, nil
}

func parseRule(entry string) (Rule, error) {
	value := strings.TrimSpace(entry)
	if value == "" {
		return Rule{}, errors.New("egress rule is empty")
	}
	host, portText := value, ""
	if index := strings.LastIndex(value, ":"); index >= 0 && strings.Count(value, ":") == 1 {
		host, portText = value[:index], value[index+1:]
	}
	// A bare IPv6 CIDR contains several colons; treat the whole string as host.
	if strings.Count(value, ":") > 1 && !strings.Contains(portText, "*") {
		if _, err := netip.ParsePrefix(value); err == nil {
			host, portText = value, "*"
		}
	}
	rule := Rule{}
	if portText == "" {
		return Rule{}, fmt.Errorf("egress rule %q must declare a port or *", entry)
	}
	if portText == "*" {
		rule.AnyPort = true
	} else {
		port, err := strconv.Atoi(portText)
		if err != nil || port <= 0 || port > 65535 {
			return Rule{}, fmt.Errorf("egress rule %q has an invalid port", entry)
		}
		rule.Port = port
	}
	if prefix, err := netip.ParsePrefix(host); err == nil {
		rule.Prefix = prefix
		return rule, nil
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		// A bare address authorizes exactly that address.
		rule.Prefix = netip.PrefixFrom(addr, addr.BitLen())
		return rule, nil
	}
	domain := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	if domain == "" || strings.ContainsAny(domain, " /") {
		return Rule{}, fmt.Errorf("egress rule %q has an invalid host", entry)
	}
	// A leading dot means "this domain and its subdomains". A bare domain is
	// exact, so "example.com" never authorizes "evil-example.com".
	rule.Domain = domain
	return rule, nil
}

// Allowed reports whether host:port may be reached.
func (a *Allowlist) Allowed(host string, port int) bool {
	if a == nil {
		return false
	}
	name := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	addr, addrErr := netip.ParseAddr(name)
	for _, rule := range a.rules {
		if !rule.AnyPort && rule.Port != port {
			continue
		}
		if rule.Prefix.IsValid() {
			if addrErr == nil && rule.Prefix.Contains(addr) {
				return true
			}
			continue
		}
		if addrErr == nil {
			// An IP literal never matches a domain rule.
			continue
		}
		if matchDomain(name, rule.Domain) {
			return true
		}
	}
	return false
}

func matchDomain(host, rule string) bool {
	if strings.HasPrefix(rule, ".") {
		suffix := strings.TrimPrefix(rule, ".")
		return host == suffix || strings.HasSuffix(host, rule)
	}
	return host == rule
}

// Rules returns a copy of the parsed rules, for diagnostics.
func (a *Allowlist) Rules() []Rule {
	if a == nil {
		return nil
	}
	out := make([]Rule, len(a.rules))
	copy(out, a.rules)
	return out
}
