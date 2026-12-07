package v6config

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/red-copilot/harness/platform/protocol"
)

// Token is one bearer credential accepted by the v6 server.
type Token struct {
	Token string        `json:"token"`
	Actor string        `json:"actor"`
	Role  protocol.Role `json:"role"`
}

// TokenFile is the strict on-disk credential document.
type TokenFile struct {
	Tokens []Token `json:"tokens"`
}

// LoadTokenFile reads and validates a v6 bearer-token file. The returned
// warnings contain non-fatal deployment hygiene issues, currently overly broad
// file permissions.
func LoadTokenFile(path string) (TokenFile, []string, error) {
	if strings.TrimSpace(path) == "" {
		return TokenFile{}, nil, errors.New("token file path is required")
	}
	file, err := os.Open(path)
	if err != nil {
		return TokenFile{}, nil, fmt.Errorf("open token file: %w", err)
	}
	defer file.Close()

	info, err := file.Stat()
	if err != nil {
		return TokenFile{}, nil, fmt.Errorf("stat token file: %w", err)
	}
	config, err := ParseTokenFile(file)
	if err != nil {
		return TokenFile{}, nil, err
	}
	var warnings []string
	if perm := info.Mode().Perm(); perm&0o077 != 0 {
		warnings = append(warnings, fmt.Sprintf("token file %s has permissions %04o; restrict it to 0600", path, perm))
	}
	return config, warnings, nil
}

// ParseTokenFile strictly decodes and validates one token document.
func ParseTokenFile(reader io.Reader) (TokenFile, error) {
	if reader == nil {
		return TokenFile{}, errors.New("token reader is nil")
	}
	var config TokenFile
	decoder := json.NewDecoder(reader)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&config); err != nil {
		return TokenFile{}, fmt.Errorf("decode token file: %w", err)
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		if err == nil {
			return TokenFile{}, errors.New("token file must contain exactly one JSON object")
		}
		return TokenFile{}, fmt.Errorf("decode trailing token JSON: %w", err)
	}
	if err := config.Validate(); err != nil {
		return TokenFile{}, err
	}
	return config, nil
}

// Validate checks the complete credential document.
func (f TokenFile) Validate() error {
	if len(f.Tokens) == 0 {
		return errors.New("token file must contain at least one token")
	}
	seen := make(map[string]struct{}, len(f.Tokens))
	for i, token := range f.Tokens {
		if strings.TrimSpace(token.Token) == "" {
			return fmt.Errorf("tokens[%d].token is required", i)
		}
		if token.Token != strings.TrimSpace(token.Token) {
			return fmt.Errorf("tokens[%d].token must not have leading or trailing whitespace", i)
		}
		if strings.TrimSpace(token.Actor) == "" {
			return fmt.Errorf("tokens[%d].actor is required", i)
		}
		if token.Actor != strings.TrimSpace(token.Actor) {
			return fmt.Errorf("tokens[%d].actor must not have leading or trailing whitespace", i)
		}
		if !token.Role.Valid() {
			return fmt.Errorf("tokens[%d].role %q is invalid", i, token.Role)
		}
		if _, exists := seen[token.Token]; exists {
			return fmt.Errorf("tokens[%d].token is duplicated", i)
		}
		seen[token.Token] = struct{}{}
	}
	return nil
}

// ValidateServer additionally requires an admin credential. Clients such as
// harnessctl may legitimately use consumer-only or worker-only token files, so
// the admin requirement belongs to harnessd rather than the shared parser.
func (f TokenFile) ValidateServer() error {
	if err := f.Validate(); err != nil {
		return err
	}
	for _, token := range f.Tokens {
		if token.Role == protocol.RoleAdmin {
			return nil
		}
	}
	return errors.New("server token file must contain at least one admin token")
}
