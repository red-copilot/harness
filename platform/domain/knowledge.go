package domain

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// KnowledgeEntry is one content-addressed executable skills entry. Command is a
// single invocation that produces verifiable output; it is never executed by the
// harness itself — a worker runs it and must still submit Facts with evidence.
type KnowledgeEntry struct {
	ID                  string `json:"id" yaml:"id"`
	CVE                 string `json:"cve,omitempty" yaml:"cve,omitempty"`
	Service             string `json:"service" yaml:"service"`
	VersionPrefix       string `json:"version_prefix,omitempty" yaml:"version_prefix,omitempty"`
	VersionMin          string `json:"version_min,omitempty" yaml:"version_min,omitempty"`
	VersionMax          string `json:"version_max,omitempty" yaml:"version_max,omitempty"`
	VersionMaxExclusive bool   `json:"version_max_exclusive,omitempty" yaml:"version_max_exclusive,omitempty"`
	Description         string `json:"description" yaml:"description"`
	Command             string `json:"command" yaml:"command"`
	Remediation         string `json:"remediation,omitempty" yaml:"remediation,omitempty"`
}

// CommandDigest is the content address of this entry's command. It is computed
// from the bytes, never read from the artifact, so an edited command changes the
// digest and invalidates any Intent that pinned the old one.
func (e KnowledgeEntry) CommandDigest() string {
	sum := sha256.Sum256([]byte(e.Command))
	return "sha256:" + hex.EncodeToString(sum[:])
}

// Validate checks one entry. Commands must be a single line so a worker cannot
// smuggle a multi-step script through the knowledge channel.
func (e KnowledgeEntry) Validate() error {
	if strings.TrimSpace(e.ID) == "" {
		return errors.New("knowledge entry id is required")
	}
	if strings.TrimSpace(e.Service) == "" {
		return fmt.Errorf("knowledge entry %q: service is required", e.ID)
	}
	if strings.TrimSpace(e.Description) == "" {
		return fmt.Errorf("knowledge entry %q: description is required", e.ID)
	}
	if strings.TrimSpace(e.Command) == "" {
		return fmt.Errorf("knowledge entry %q: command is required", e.ID)
	}
	if strings.ContainsAny(e.Command, "\r\n") {
		return fmt.Errorf("knowledge entry %q: command must be a single line", e.ID)
	}
	if strings.Contains(e.Command, "\x00") {
		return fmt.Errorf("knowledge entry %q: command contains a NUL byte", e.ID)
	}
	if e.VersionPrefix != strings.TrimSpace(e.VersionPrefix) {
		return fmt.Errorf("knowledge entry %q: version prefix must not have surrounding whitespace", e.ID)
	}
	if e.VersionMin != strings.TrimSpace(e.VersionMin) {
		return fmt.Errorf("knowledge entry %q: version minimum must not have surrounding whitespace", e.ID)
	}
	if e.VersionMax != strings.TrimSpace(e.VersionMax) {
		return fmt.Errorf("knowledge entry %q: version maximum must not have surrounding whitespace", e.ID)
	}
	if e.VersionPrefix != "" && e.hasVersionRange() {
		return fmt.Errorf("knowledge entry %q: version prefix and version range are ambiguous", e.ID)
	}
	if e.VersionMaxExclusive && e.VersionMax == "" {
		return fmt.Errorf("knowledge entry %q: version maximum exclusive flag requires a version maximum", e.ID)
	}
	if _, _, err := parseVersionRange(e.VersionMin, e.VersionMax, e.VersionMaxExclusive); err != nil {
		return fmt.Errorf("knowledge entry %q: %w", e.ID, err)
	}
	return nil
}

func (e KnowledgeEntry) hasVersionRange() bool {
	return e.VersionMin != "" || e.VersionMax != ""
}

// KnowledgeBase is an immutable, sorted set of entries with a content digest.
// Construction fails closed: a malformed or duplicated entry rejects the whole
// base, because a partially loaded knowledge base is worse than none.
type KnowledgeBase struct {
	entries []KnowledgeEntry
	digest  string
}

// NewKnowledgeBase validates, sorts and digests entries.
func NewKnowledgeBase(entries []KnowledgeEntry) (*KnowledgeBase, error) {
	if len(entries) == 0 {
		return nil, errors.New("knowledge base is empty")
	}
	sorted := make([]KnowledgeEntry, len(entries))
	copy(sorted, entries)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].ID < sorted[j].ID })
	for i, entry := range sorted {
		if err := entry.Validate(); err != nil {
			return nil, err
		}
		if i > 0 && sorted[i-1].ID == entry.ID {
			return nil, fmt.Errorf("knowledge entry %q is duplicated", entry.ID)
		}
	}
	encoded, err := json.Marshal(sorted)
	if err != nil {
		return nil, fmt.Errorf("encode knowledge base: %w", err)
	}
	sum := sha256.Sum256(encoded)
	return &KnowledgeBase{entries: sorted, digest: "sha256:" + hex.EncodeToString(sum[:])}, nil
}

// Digest is the content digest of the whole base.
func (k *KnowledgeBase) Digest() string {
	if k == nil {
		return ""
	}
	return k.digest
}

// Entries returns a copy of the sorted entries.
func (k *KnowledgeBase) Entries() []KnowledgeEntry {
	if k == nil {
		return nil
	}
	out := make([]KnowledgeEntry, len(k.entries))
	copy(out, k.entries)
	return out
}

// Lookup returns one entry by id.
func (k *KnowledgeBase) Lookup(id string) (KnowledgeEntry, bool) {
	if k == nil {
		return KnowledgeEntry{}, false
	}
	for _, entry := range k.entries {
		if entry.ID == id {
			return entry, true
		}
	}
	return KnowledgeEntry{}, false
}

// Candidates returns entries whose service appears in one of the given banners
// and whose version constraint is consistent with what the banner shows. A
// range matches any parsed version token in the banner; a prefix keeps the
// legacy literal-substring behavior. An entry with neither matches on service
// alone.
//
// This remains a candidate filter: it never claims that a target is vulnerable,
// only that an entry is worth trying.
func (k *KnowledgeBase) Candidates(banners []string, limit int) []KnowledgeEntry {
	if k == nil || limit <= 0 {
		return nil
	}
	out := make([]KnowledgeEntry, 0, min(limit, len(k.entries)))
	for _, entry := range k.entries {
		if len(out) >= limit {
			break
		}
		if k.matches(entry, banners) {
			out = append(out, entry)
		}
	}
	return out
}

func (k *KnowledgeBase) matches(entry KnowledgeEntry, banners []string) bool {
	for _, banner := range banners {
		lower := strings.ToLower(banner)
		if !strings.Contains(lower, strings.ToLower(entry.Service)) {
			continue
		}
		if !entry.hasVersionRange() {
			if entry.VersionPrefix == "" || strings.Contains(banner, entry.VersionPrefix) {
				return true
			}
			continue
		}
		minimum, maximum, err := parseVersionRange(entry.VersionMin, entry.VersionMax, entry.VersionMaxExclusive)
		if err != nil {
			continue
		}
		for _, raw := range versionTokens(banner) {
			version, ok := parseVersion(raw)
			if ok && versionInRange(version, minimum, maximum, entry.VersionMaxExclusive) {
				return true
			}
		}
	}
	return false
}

type versionStage uint8

const (
	versionAlpha versionStage = iota + 1
	versionBeta
	versionRC
	versionRelease
)

type parsedVersion struct {
	components []uint64
	stage      versionStage
	suffix     uint64
}

const maxVersionLength = 128

// parseVersion accepts the banner forms used by the seed knowledge base:
// optional v, dot-separated decimal components, an optional alpha/beta/rc,
// patch or letter suffix, and an opaque build suffix. Malformed input fails.
func parseVersion(raw string) (parsedVersion, bool) {
	if raw == "" || len(raw) > maxVersionLength {
		return parsedVersion{}, false
	}
	i := 0
	if raw[i] == 'v' || raw[i] == 'V' {
		i++
		if i == len(raw) || !isDigit(raw[i]) {
			return parsedVersion{}, false
		}
	}

	components := make([]uint64, 0, 4)
	for {
		component, next, ok := parseDecimal(raw, i)
		if !ok || len(components) >= 16 {
			return parsedVersion{}, false
		}
		components = append(components, component)
		i = next
		if i == len(raw) || raw[i] != '.' {
			break
		}
		i++
		if i == len(raw) || !isDigit(raw[i]) {
			return parsedVersion{}, false
		}
	}

	stage, suffix, next, ok := parseVersionSuffix(raw, i)
	if !ok || next != len(raw) {
		return parsedVersion{}, false
	}
	return parsedVersion{components: components, stage: stage, suffix: suffix}, true
}

func parseVersionSuffix(raw string, i int) (versionStage, uint64, int, bool) {
	if i == len(raw) {
		return versionRelease, 0, i, true
	}
	if raw[i] == '+' || raw[i] == '~' {
		if i+1 == len(raw) {
			return 0, 0, 0, false
		}
		return versionRelease, 0, len(raw), true
	}

	separated := false
	if raw[i] == '-' || raw[i] == '_' {
		separated = true
		i++
		if i == len(raw) {
			return 0, 0, 0, false
		}
	}

	stage := versionRelease
	suffix := uint64(0)
	if parsedStage, next, ok := parseVersionStage(raw, i); ok {
		stage = parsedStage
		i = next
		if i < len(raw) && isDigit(raw[i]) {
			number, next, ok := parseDecimal(raw, i)
			if !ok {
				return 0, 0, 0, false
			}
			suffix = number
			i = next
		}
	} else if (raw[i] == 'p' || raw[i] == 'P') && i+1 < len(raw) && isDigit(raw[i+1]) {
		number, next, ok := parseDecimal(raw, i+1)
		if !ok {
			return 0, 0, 0, false
		}
		suffix = number
		i = next
	} else if isLetter(raw[i]) {
		if separated {
			return versionRelease, 0, len(raw), true
		}
		letterSuffix, next, ok := parseLetterSuffix(raw, i)
		if !ok {
			return 0, 0, 0, false
		}
		suffix = letterSuffix
		i = next
		if i < len(raw) && isDigit(raw[i]) {
			number, next, ok := parseDecimal(raw, i)
			if !ok {
				return 0, 0, 0, false
			}
			suffix = number
			i = next
		}
	} else if separated {
		return versionRelease, 0, len(raw), true
	} else {
		return 0, 0, 0, false
	}

	if !isBuildBoundary(raw, i) {
		return 0, 0, 0, false
	}
	return stage, suffix, len(raw), true
}

func parseVersionStage(raw string, i int) (versionStage, int, bool) {
	for _, candidate := range []struct {
		word  string
		stage versionStage
	}{
		{"alpha", versionAlpha},
		{"beta", versionBeta},
		{"rc", versionRC},
	} {
		end := i + len(candidate.word)
		if end <= len(raw) && strings.EqualFold(raw[i:end], candidate.word) {
			return candidate.stage, end, true
		}
	}
	return 0, i, false
}

func parseLetterSuffix(raw string, i int) (uint64, int, bool) {
	start := i
	var suffix uint64
	for i < len(raw) && isLetter(raw[i]) {
		value := raw[i] | 0x20
		if value < 'a' || value > 'z' {
			return 0, i, false
		}
		digit := uint64(value-'a') + 1
		if suffix > (^uint64(0)-digit)/26 {
			return 0, i, false
		}
		suffix = suffix*26 + digit
		i++
	}
	if i == start {
		return 0, i, false
	}
	return suffix, i, true
}

func parseDecimal(raw string, i int) (uint64, int, bool) {
	start := i
	for i < len(raw) && isDigit(raw[i]) {
		i++
	}
	if i == start {
		return 0, i, false
	}
	value, err := strconv.ParseUint(raw[start:i], 10, 64)
	if err != nil {
		return 0, i, false
	}
	return value, i, true
}

func parseVersionRange(minimum, maximum string, maximumExclusive bool) (*parsedVersion, *parsedVersion, error) {
	var minVersion *parsedVersion
	if minimum != "" {
		parsed, ok := parseVersion(minimum)
		if !ok {
			return nil, nil, fmt.Errorf("version minimum %q is malformed", minimum)
		}
		minVersion = &parsed
	}
	var maxVersion *parsedVersion
	if maximum != "" {
		parsed, ok := parseVersion(maximum)
		if !ok {
			return nil, nil, fmt.Errorf("version maximum %q is malformed", maximum)
		}
		maxVersion = &parsed
	}
	if minVersion != nil && maxVersion != nil {
		switch comparison := compareVersions(*minVersion, *maxVersion); {
		case comparison > 0:
			return nil, nil, errors.New("version range minimum exceeds maximum")
		case comparison == 0 && maximumExclusive:
			return nil, nil, errors.New("version range is empty")
		}
	}
	return minVersion, maxVersion, nil
}

func versionInRange(version parsedVersion, minimum, maximum *parsedVersion, maximumExclusive bool) bool {
	if minimum != nil && compareVersions(version, *minimum) < 0 {
		return false
	}
	if maximum != nil {
		comparison := compareVersions(version, *maximum)
		if comparison > 0 || comparison == 0 && maximumExclusive {
			return false
		}
	}
	return true
}

func compareVersions(left, right parsedVersion) int {
	components := max(len(left.components), len(right.components))
	for i := 0; i < components; i++ {
		leftComponent := uint64(0)
		if i < len(left.components) {
			leftComponent = left.components[i]
		}
		rightComponent := uint64(0)
		if i < len(right.components) {
			rightComponent = right.components[i]
		}
		if leftComponent < rightComponent {
			return -1
		}
		if leftComponent > rightComponent {
			return 1
		}
	}
	if left.stage < right.stage {
		return -1
	}
	if left.stage > right.stage {
		return 1
	}
	if left.suffix < right.suffix {
		return -1
	}
	if left.suffix > right.suffix {
		return 1
	}
	return 0
}

func versionTokens(banner string) []string {
	var tokens []string
	for i := 0; i < len(banner); {
		if !startsVersionToken(banner, i) {
			i++
			continue
		}
		start := i
		i++
		for i < len(banner) && isVersionTokenByte(banner[i]) {
			i++
		}
		token := strings.TrimRight(banner[start:i], ".")
		if token != "" {
			tokens = append(tokens, token)
		}
	}
	return tokens
}

func startsVersionToken(raw string, i int) bool {
	if i > 0 && (isAlphaNumeric(raw[i-1]) || raw[i-1] == '.') {
		return false
	}
	if isDigit(raw[i]) {
		return true
	}
	return (raw[i] == 'v' || raw[i] == 'V') && i+1 < len(raw) && isDigit(raw[i+1])
}

func isVersionTokenByte(value byte) bool {
	return isAlphaNumeric(value) || value == '.' || value == '-' || value == '_' || value == '+' || value == '~'
}

func isBuildBoundary(raw string, i int) bool {
	if i == len(raw) {
		return true
	}
	switch raw[i] {
	case '+', '-', '~', '_', '.':
		return true
	default:
		return false
	}
}

func isAlphaNumeric(value byte) bool {
	return isDigit(value) || isLetter(value)
}

func isDigit(value byte) bool {
	return value >= '0' && value <= '9'
}

func isLetter(value byte) bool {
	return value >= 'a' && value <= 'z' || value >= 'A' && value <= 'Z'
}

// KnowledgeRetriever is an optional pack capability: the pack owns its knowledge
// artifact, the dispatcher only asks for it.
type KnowledgeRetriever interface {
	Knowledge() *KnowledgeBase
}

// KnowledgeOf returns the pack's base, or nil when the pack carries none.
func KnowledgeOf(pack DomainPack) *KnowledgeBase {
	if pack == nil {
		return nil
	}
	retriever, ok := pack.(KnowledgeRetriever)
	if !ok || nilPack(retriever) {
		return nil
	}
	return retriever.Knowledge()
}

// KnowledgeRef is the Intent payload fragment that pins one entry by content.
// It lives in the sealed payload; the dispatcher verifies it before dispatch.
type KnowledgeRef struct {
	ID     string `json:"id"`
	SHA256 string `json:"sha256"`
}

// CheckKnowledgePin validates a sealed Intent payload against a knowledge base.
// A payload without a knowledge key is fine; a payload whose knowledge key is
// present but malformed is rejected — silently ignoring it would let a smuggled
// object ride along inside the task envelope.
func CheckKnowledgePin(base *KnowledgeBase, payload []byte) error {
	if len(payload) == 0 {
		return nil
	}
	var probe struct {
		Knowledge json.RawMessage `json:"knowledge"`
	}
	if err := json.Unmarshal(payload, &probe); err != nil {
		// The payload shape belongs to the pack; only an explicit knowledge
		// reference is our concern.
		return nil
	}
	if len(probe.Knowledge) == 0 || string(probe.Knowledge) == "null" {
		return nil
	}
	decoder := json.NewDecoder(bytes.NewReader(probe.Knowledge))
	decoder.DisallowUnknownFields()
	var ref KnowledgeRef
	if err := decoder.Decode(&ref); err != nil {
		return fmt.Errorf("knowledge reference is malformed: %w", err)
	}
	if strings.TrimSpace(ref.ID) == "" || strings.TrimSpace(ref.SHA256) == "" {
		return errors.New("knowledge reference requires both id and sha256")
	}
	if base == nil {
		return fmt.Errorf("intent pins knowledge %q but the pack carries none", ref.ID)
	}
	entry, ok := base.Lookup(ref.ID)
	if !ok {
		return fmt.Errorf("intent pins unknown knowledge %q", ref.ID)
	}
	if digest := entry.CommandDigest(); ref.SHA256 != digest {
		return fmt.Errorf("knowledge %q digest mismatch: intent=%q artifact=%q", ref.ID, ref.SHA256, digest)
	}
	return nil
}
