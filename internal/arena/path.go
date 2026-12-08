package arena

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// segment is one step of a document path: a map key or an array index.
type segment struct {
	key   string
	index int
	isIdx bool
}

// parsePath accepts the small path language the config needs: "$", "$.a.b",
// "$[0]", "$.a[0].b", and the same without the leading "$". It deliberately
// stops there: a general expression language would be unverifiable at load
// time, and every construct it adds is a way for a config to be silently wrong.
func parsePath(path string) ([]segment, error) {
	path = strings.TrimSpace(path)
	if path == "" || path == "$" {
		return nil, nil
	}
	path = strings.TrimPrefix(path, "$")
	path = strings.TrimPrefix(path, ".")

	var segments []segment
	for i := 0; i < len(path); {
		switch path[i] {
		case '.':
			i++
		case '[':
			end := strings.IndexByte(path[i:], ']')
			if end < 0 {
				return nil, fmt.Errorf("unterminated index in %q", path)
			}
			raw := path[i+1 : i+end]
			index, err := strconv.Atoi(raw)
			if err != nil || index < 0 {
				return nil, fmt.Errorf("invalid index %q in %q", raw, path)
			}
			segments = append(segments, segment{index: index, isIdx: true})
			i += end + 1
		default:
			end := len(path)
			for j := i; j < len(path); j++ {
				if path[j] == '.' || path[j] == '[' {
					end = j
					break
				}
			}
			key := path[i:end]
			if key == "" {
				return nil, fmt.Errorf("empty key in %q", path)
			}
			segments = append(segments, segment{key: key})
			i = end
		}
	}
	return segments, nil
}

// lookup walks a decoded JSON document. A missing path is (nil, false), which
// callers must treat as a config error rather than an empty value.
func lookup(doc any, path string) (any, bool) {
	segments, err := parsePath(path)
	if err != nil {
		return nil, false
	}
	current := doc
	for _, seg := range segments {
		if seg.isIdx {
			items, ok := current.([]any)
			if !ok || seg.index >= len(items) {
				return nil, false
			}
			current = items[seg.index]
			continue
		}
		object, ok := current.(map[string]any)
		if !ok {
			return nil, false
		}
		current, ok = object[seg.key]
		if !ok {
			return nil, false
		}
	}
	return current, true
}

func asString(value any) (string, bool) {
	switch typed := value.(type) {
	case string:
		return typed, true
	case json.Number:
		return typed.String(), true
	case float64:
		return strconv.FormatFloat(typed, 'f', -1, 64), true
	case bool:
		return strconv.FormatBool(typed), true
	default:
		return "", false
	}
}

func asFloat(value any) (float64, bool) {
	switch typed := value.(type) {
	case float64:
		return typed, true
	case json.Number:
		number, err := typed.Float64()
		return number, err == nil
	case string:
		number, err := strconv.ParseFloat(typed, 64)
		return number, err == nil
	default:
		return 0, false
	}
}

func asBool(value any) (bool, bool) {
	switch typed := value.(type) {
	case bool:
		return typed, true
	case string:
		parsed, err := strconv.ParseBool(typed)
		return parsed, err == nil
	case json.Number:
		number, err := typed.Int64()
		return number != 0, err == nil
	default:
		return false, false
	}
}

// asStrings accepts a single address or a list of them: platforms disagree on
// whether one target is a string or a one-element array.
func asStrings(value any) ([]string, bool) {
	switch typed := value.(type) {
	case string:
		if typed == "" {
			return nil, false
		}
		return []string{typed}, true
	case []any:
		out := make([]string, 0, len(typed))
		for _, item := range typed {
			text, ok := asString(item)
			if !ok {
				return nil, false
			}
			out = append(out, text)
		}
		return out, len(out) > 0
	default:
		return nil, false
	}
}

// Placeholder names a value the adapter substitutes. Two names only: adding a
// third means the config needs logic, and logic belongs in an adapter.
const (
	placeholderID         = "id"
	placeholderSubmission = "submission"
)

// render substitutes placeholders. Unknown names are a load-time error, so a
// typo like {{ID}} cannot silently send an empty string to a platform.
func render(template, id, submission string) (string, error) {
	var builder strings.Builder
	rest := template
	for {
		start := strings.Index(rest, "{{")
		if start < 0 {
			builder.WriteString(rest)
			return builder.String(), nil
		}
		builder.WriteString(rest[:start])
		end := strings.Index(rest[start:], "}}")
		if end < 0 {
			return "", fmt.Errorf("unterminated placeholder in %q", template)
		}
		name := strings.TrimSpace(rest[start+2 : start+end])
		switch name {
		case placeholderID:
			builder.WriteString(id)
		case placeholderSubmission:
			builder.WriteString(submission)
		default:
			return "", fmt.Errorf("unknown placeholder %q in %q", name, template)
		}
		rest = rest[start+end+2:]
	}
}

// placeholders lists the placeholder names used by a template, for validation.
func placeholders(template string) ([]string, error) {
	var names []string
	rest := template
	for {
		start := strings.Index(rest, "{{")
		if start < 0 {
			return names, nil
		}
		end := strings.Index(rest[start:], "}}")
		if end < 0 {
			return nil, fmt.Errorf("unterminated placeholder in %q", template)
		}
		names = append(names, strings.TrimSpace(rest[start+2:start+end]))
		rest = rest[start+end+2:]
	}
}
