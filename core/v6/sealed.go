package v6

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
)

// RedactedValue replaces each registered secret value before persistence.
const RedactedValue = "[REDACTED]"

// Redactor removes only explicitly registered secret values. It never uses a
// value's shape as a redaction signal: recovered flags remain evidence.
type Redactor struct{ values []string }

// NewRedactor returns a redactor with deterministic longest-first matching.
func NewRedactor(values ...string) *Redactor {
	seen := make(map[string]struct{}, len(values))
	unique := make([]string, 0, len(values))
	for _, value := range values {
		if value == "" {
			continue
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		unique = append(unique, value)
	}
	sort.Slice(unique, func(i, j int) bool {
		if len(unique[i]) == len(unique[j]) {
			return unique[i] < unique[j]
		}
		return len(unique[i]) > len(unique[j])
	})
	return &Redactor{values: unique}
}

// Redact replaces registered secrets in value.
func (r *Redactor) Redact(value string) string {
	if r != nil {
		for _, secret := range r.values {
			value = strings.ReplaceAll(value, secret, RedactedValue)
		}
	}
	return value
}

// RedactJSON recursively redacts registered secrets in JSON strings and object
// keys while preserving structure.
func (r *Redactor) RedactJSON(value []byte) ([]byte, error) {
	if len(value) == 0 {
		return nil, errors.New("json payload is empty")
	}
	var decoded any
	if err := json.Unmarshal(value, &decoded); err != nil {
		return nil, fmt.Errorf("decode json payload: %w", err)
	}
	redacted := redactJSONValue(r, decoded)
	data, err := canonicalJSON(redacted)
	if err != nil {
		return nil, fmt.Errorf("encode redacted json payload: %w", err)
	}
	return data, nil
}

func redactJSONValue(r *Redactor, value any) any {
	switch typed := value.(type) {
	case string:
		return r.Redact(typed)
	case []any:
		out := make([]any, len(typed))
		for i := range typed {
			out[i] = redactJSONValue(r, typed[i])
		}
		return out
	case map[string]any:
		keys := make([]string, 0, len(typed))
		for key := range typed {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		out := make(map[string]any, len(typed))
		for _, original := range keys {
			key := r.Redact(original)
			candidate := key
			for suffix := 2; ; suffix++ {
				if _, exists := out[candidate]; !exists {
					break
				}
				candidate = fmt.Sprintf("%s#%d", key, suffix)
			}
			out[candidate] = redactJSONValue(r, typed[original])
		}
		return out
	default:
		return value
	}
}

// SealedText is text that has passed through a Redactor. Its zero value is
// invalid and cannot be used by a domain write.
type SealedText struct {
	value  string
	sealed bool
}

// SealText redacts and marks text as sealed.
func SealText(r *Redactor, value string) SealedText {
	return SealedText{value: r.Redact(value), sealed: true}
}

// String returns the sealed, redacted value.
func (s SealedText) String() string { return s.value }

// IsZero reports whether the value was not sealed.
func (s SealedText) IsZero() bool { return !s.sealed }

// MarshalJSON emits the sealed text as a JSON string.
func (s SealedText) MarshalJSON() ([]byte, error) {
	if !s.sealed {
		return nil, errors.New("unsealed text cannot be marshaled")
	}
	return json.Marshal(s.value)
}

// UnmarshalJSON restores already-sealed text from storage.
func (s *SealedText) UnmarshalJSON(data []byte) error {
	if s == nil {
		return errors.New("sealed text receiver is nil")
	}
	var value string
	if err := json.Unmarshal(data, &value); err != nil {
		return fmt.Errorf("decode sealed text: %w", err)
	}
	s.value = value
	s.sealed = true
	return nil
}

// SealedJSON is canonical JSON that has passed through a Redactor. Its zero
// value is invalid and cannot be used by a domain write.
type SealedJSON struct {
	value  []byte
	sealed bool
}

// SealJSON redacts and canonicalizes a JSON payload.
func SealJSON(r *Redactor, value []byte) (SealedJSON, error) {
	redacted, err := r.RedactJSON(value)
	if err != nil {
		return SealedJSON{}, err
	}
	return SealedJSON{value: append([]byte(nil), redacted...), sealed: true}, nil
}

// Bytes returns a copy of the sealed, canonical JSON.
func (s SealedJSON) Bytes() []byte { return append([]byte(nil), s.value...) }

// IsZero reports whether the value was not sealed.
func (s SealedJSON) IsZero() bool { return !s.sealed }

// MarshalJSON emits the sealed JSON value without a second encoding layer.
func (s SealedJSON) MarshalJSON() ([]byte, error) {
	if !s.sealed {
		return nil, errors.New("unsealed json cannot be marshaled")
	}
	if !json.Valid(s.value) {
		return nil, errors.New("sealed json is invalid")
	}
	return append([]byte(nil), s.value...), nil
}

// UnmarshalJSON restores already-sealed canonical JSON from storage.
func (s *SealedJSON) UnmarshalJSON(data []byte) error {
	if s == nil {
		return errors.New("sealed json receiver is nil")
	}
	if !json.Valid(data) {
		return errors.New("sealed json is invalid")
	}
	var buf bytes.Buffer
	if err := json.Compact(&buf, data); err != nil {
		return fmt.Errorf("compact sealed json: %w", err)
	}
	s.value = append(s.value[:0], buf.Bytes()...)
	s.sealed = true
	return nil
}

// Validate checks that a sealed JSON value is present and valid.
func (s SealedJSON) Validate() error {
	if !s.sealed {
		return errors.New("json payload is not sealed")
	}
	if !json.Valid(s.value) {
		return errors.New("sealed json is invalid")
	}
	return nil
}

func canonicalJSON(value any) ([]byte, error) {
	var buf bytes.Buffer
	encoder := json.NewEncoder(&buf)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}
