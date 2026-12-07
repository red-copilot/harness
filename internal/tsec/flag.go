package tsec

import (
	"regexp"
	"strings"

	"github.com/red-copilot/harness/platform/protocol"
)

var (
	flagMarkerPattern = regexp.MustCompile("(?i)HARNESS_FLAG\\s*=\\s*([^\\s\"'`,;]+)")
	flagValuePattern  = regexp.MustCompile(`(?i)\bflag\{[^{}\r\n]+\}`)
)

// ExtractFlags returns unique flag-like values in first-seen order. It accepts
// both HARNESS_FLAG=value markers and bare flag{...}/FLAG{...} values. Obvious
// examples such as flag{...} and flag{<value>} are discarded.
func ExtractFlags(texts ...string) []string {
	seen := make(map[string]struct{})
	flags := make([]string, 0)
	add := func(value string, marker bool) {
		value = strings.TrimSpace(strings.Trim(value, ".,;:!?)]"))
		if !isFlagCandidate(value, marker) {
			return
		}
		if _, ok := seen[value]; ok {
			return
		}
		seen[value] = struct{}{}
		flags = append(flags, value)
	}
	for _, text := range texts {
		for _, match := range flagMarkerPattern.FindAllStringSubmatch(text, -1) {
			if len(match) > 1 {
				add(match[1], true)
			}
		}
		for _, value := range flagValuePattern.FindAllString(text, -1) {
			add(value, false)
		}
	}
	return flags
}

// ExtractFlagsFromFacts scans fact descriptions and payloads. Flags are
// deliverables and are intentionally not redacted by shape.
func ExtractFlagsFromFacts(facts []protocol.FactView) []string {
	texts := make([]string, 0, len(facts)*2)
	for _, fact := range facts {
		texts = append(texts, fact.Description)
		if len(fact.Payload) > 0 {
			texts = append(texts, string(fact.Payload))
		}
	}
	return ExtractFlags(texts...)
}

// MaskFlag renders a non-reversible-looking placeholder for result files that
// opt into redaction.
func MaskFlag(flag string) string {
	flag = strings.TrimSpace(flag)
	if flag == "" {
		return ""
	}
	if open := strings.IndexByte(flag, '{'); open > 0 && strings.HasSuffix(flag, "}") {
		return flag[:open] + "{redacted}"
	}
	return "[redacted-flag]"
}

func isFlagCandidate(value string, marker bool) bool {
	value = strings.TrimSpace(value)
	if len(value) < 6 || len(value) > 4096 {
		return false
	}
	if strings.ContainsAny(value, " \t\r\n<>…") || strings.Contains(value, "...") {
		return false
	}
	if marker {
		return true
	}
	if !strings.HasPrefix(strings.ToLower(value), "flag{") || !strings.HasSuffix(value, "}") {
		return false
	}
	return strings.TrimSpace(value[5:len(value)-1]) != ""
}
