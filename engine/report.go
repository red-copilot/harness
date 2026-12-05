package engine

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
)

const reportProtocolInstruction = "Preferred: use a file-writing tool to replace /workspace/report.json with exactly one JSON object before you finish. If writing the file fails, ending your turn with that single JSON object as your final message is also accepted. Each tool invocation is hard-limited to 30 seconds; keep commands shorter and split long scans.\n"

// decodeReport decodes one protocol report object. Unknown fields are tolerated
// (models routinely add notes or commentary). If the payload is prose that
// embeds exactly one JSON object, that object is extracted; anything else fails
// closed.
func decodeReport(data []byte, out any) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return errors.New("report must contain one JSON object")
	}
	if trimmed[0] != '{' {
		extracted, ok := extractJSONObject(trimmed)
		if !ok {
			return errors.New("report must contain one JSON object")
		}
		trimmed = extracted
	}
	decoder := json.NewDecoder(bytes.NewReader(trimmed))
	if err := decoder.Decode(out); err != nil {
		return err
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		if err == nil {
			return errors.New("report contains multiple JSON values")
		}
		return err
	}
	return nil
}

// extractJSONObject finds the first balanced top-level JSON object in text.
// Models often wrap the protocol object in a sentence or a fenced block; the
// object itself is still the only payload the kernel reads.
func extractJSONObject(text []byte) ([]byte, bool) {
	start := bytes.IndexByte(text, '{')
	if start < 0 {
		return nil, false
	}
	depth := 0
	inString := false
	escaped := false
	for i := start; i < len(text); i++ {
		c := text[i]
		switch {
		case escaped:
			escaped = false
		case c == '\\' && inString:
			escaped = true
		case c == '"':
			inString = !inString
		case inString:
		case c == '{':
			depth++
		case c == '}':
			depth--
			if depth == 0 {
				return text[start : i+1], true
			}
		}
	}
	return nil, false
}
