package v6config

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
)

// DispatchConfig is the validated CLI-to-dispatcher configuration.
type DispatchConfig struct {
	WorkerCommands     [][]string
	WorkerCapabilities []string
	ProjectIDs         []string
	PollInterval       time.Duration
	LeaseTTL           time.Duration
	HeartbeatInterval  time.Duration
	StagnationWindow   time.Duration
}

// BuildDispatchConfig parses repeatable command lines and validates dispatcher
// cadence. Each worker command is a single command line; quoting and escaping
// are interpreted by ParseCommandLine, not by a shell.
func BuildDispatchConfig(workerCommands, capabilities, projects []string, poll, leaseTTL, heartbeat, stagnation time.Duration) (DispatchConfig, error) {
	if len(workerCommands) == 0 {
		return DispatchConfig{}, errors.New("at least one --worker-command is required")
	}
	parsedCommands := make([][]string, 0, len(workerCommands))
	for i, value := range workerCommands {
		command, err := ParseCommandLine(value)
		if err != nil {
			return DispatchConfig{}, fmt.Errorf("worker-command[%d]: %w", i, err)
		}
		parsedCommands = append(parsedCommands, command)
	}

	uniqueCapabilities := make([]string, 0, len(capabilities))
	seenCapabilities := make(map[string]struct{}, len(capabilities))
	for i, capability := range capabilities {
		capability = strings.TrimSpace(capability)
		if capability == "" {
			return DispatchConfig{}, fmt.Errorf("worker-capability[%d] is empty", i)
		}
		if _, exists := seenCapabilities[capability]; exists {
			return DispatchConfig{}, fmt.Errorf("worker capability %q is duplicated", capability)
		}
		seenCapabilities[capability] = struct{}{}
		uniqueCapabilities = append(uniqueCapabilities, capability)
	}

	uniqueProjects := make([]string, 0, len(projects))
	seenProjects := make(map[string]struct{}, len(projects))
	for i, project := range projects {
		project = strings.TrimSpace(project)
		if project == "" {
			return DispatchConfig{}, fmt.Errorf("project[%d] is empty", i)
		}
		if _, exists := seenProjects[project]; exists {
			return DispatchConfig{}, fmt.Errorf("project %q is duplicated", project)
		}
		seenProjects[project] = struct{}{}
		uniqueProjects = append(uniqueProjects, project)
	}

	if poll <= 0 {
		return DispatchConfig{}, errors.New("poll interval must be positive")
	}
	if leaseTTL < time.Second {
		return DispatchConfig{}, errors.New("lease TTL must be at least one second")
	}
	if heartbeat <= 0 {
		return DispatchConfig{}, errors.New("heartbeat interval must be positive")
	}
	if heartbeat >= leaseTTL {
		return DispatchConfig{}, errors.New("heartbeat interval must be shorter than lease TTL")
	}
	if stagnation <= 0 {
		return DispatchConfig{}, errors.New("stagnation window must be positive")
	}
	return DispatchConfig{
		WorkerCommands:     parsedCommands,
		WorkerCapabilities: uniqueCapabilities,
		ProjectIDs:         uniqueProjects,
		PollInterval:       poll,
		LeaseTTL:           leaseTTL,
		HeartbeatInterval:  heartbeat,
		StagnationWindow:   stagnation,
	}, nil
}

// ParseCommandLine splits one command line into exec-style argv. It supports
// whitespace separation, single and double quotes, and backslash escaping. It
// deliberately performs no shell expansion or command substitution.
func ParseCommandLine(value string) ([]string, error) {
	var args []string
	var current strings.Builder
	quote := rune(0)
	escaped := false
	haveToken := false
	flush := func() {
		if haveToken {
			args = append(args, current.String())
			current.Reset()
			haveToken = false
		}
	}
	runes := []rune(value)
	for i, r := range runes {
		if escaped {
			current.WriteRune(r)
			haveToken = true
			escaped = false
			continue
		}
		if quote == '\'' {
			if r == '\'' {
				quote = 0
			} else {
				current.WriteRune(r)
			}
			haveToken = true
			continue
		}
		if quote == '"' {
			switch r {
			case '"':
				quote = 0
			case '\\':
				if i+1 < len(runes) && (runes[i+1] == '"' || runes[i+1] == '\\') {
					escaped = true
				} else {
					current.WriteRune(r)
				}
			default:
				current.WriteRune(r)
			}
			haveToken = true
			continue
		}
		switch r {
		case '\\':
			escaped = true
			haveToken = true
		case '\'', '"':
			quote = r
			haveToken = true
		case ' ', '\t', '\n', '\r':
			flush()
		default:
			current.WriteRune(r)
			haveToken = true
		}
	}
	if escaped {
		return nil, errors.New("command line ends with an incomplete escape")
	}
	if quote != 0 {
		return nil, errors.New("command line contains an unterminated quote")
	}
	flush()
	if len(args) == 0 || strings.TrimSpace(args[0]) == "" {
		return nil, errors.New("command line is empty")
	}
	return args, nil
}

// NewCommandID returns a fresh protocol-safe command identifier.
func NewCommandID(prefix string) string {
	prefix = strings.TrimSpace(prefix)
	if prefix == "" {
		prefix = "cmd"
	}
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err == nil {
		return prefix + "-" + hex.EncodeToString(raw[:])
	}
	return fmt.Sprintf("%s-%d", prefix, time.Now().UnixNano())
}
