package v6config

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/red-copilot/harness/platform/protocol"
)

const tokenBytes = 32

// GenerateTokenFile creates the three deployment credentials needed by the v6
// server and dispatcher. Existing files are preserved unless force is set.
func GenerateTokenFile(path string, force bool) (TokenFile, error) {
	if strings.TrimSpace(path) == "" {
		return TokenFile{}, errors.New("token file path is required")
	}
	if !force {
		if _, err := os.Lstat(path); err == nil {
			return TokenFile{}, fmt.Errorf("refusing to overwrite existing token file %s", path)
		} else if !os.IsNotExist(err) {
			return TokenFile{}, fmt.Errorf("inspect token file %s: %w", path, err)
		}
	}

	tokens := make([]Token, 0, 4)
	for _, spec := range []struct {
		actor string
		role  protocol.Role
	}{
		{actor: "admin", role: protocol.RoleAdmin},
		{actor: "consumer", role: protocol.RoleConsumer},
		{actor: "planner", role: protocol.RolePlanner},
		{actor: "worker", role: protocol.RoleWorker},
	} {
		token, err := newToken()
		if err != nil {
			return TokenFile{}, err
		}
		tokens = append(tokens, Token{Token: token, Actor: spec.actor, Role: spec.role})
	}
	config := TokenFile{Tokens: tokens}
	if err := config.Validate(); err != nil {
		return TokenFile{}, fmt.Errorf("validate generated token file: %w", err)
	}
	data, err := json.MarshalIndent(config, "", "  ")
	if err != nil {
		return TokenFile{}, fmt.Errorf("encode generated token file: %w", err)
	}
	data = append(data, '\n')
	if force {
		err = writeTokenFileAtomic(path, data)
	} else {
		err = writeTokenFileExclusive(path, data)
	}
	if err != nil {
		return TokenFile{}, err
	}
	return config, nil
}

func newToken() (string, error) {
	raw := make([]byte, tokenBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("generate bearer token: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

func writeTokenFileExclusive(path string, data []byte) (err error) {
	dir := filepath.Dir(path)
	if dir != "." {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return fmt.Errorf("create token file directory: %w", err)
		}
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		if os.IsExist(err) {
			return fmt.Errorf("refusing to overwrite existing token file %s", path)
		}
		return fmt.Errorf("create token file %s: %w", path, err)
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(path)
		}
	}()
	if err := writeAndSync(file, data); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("close token file %s: %w", path, err)
	}
	if err := syncDirectory(dir); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func writeTokenFileAtomic(path string, data []byte) (err error) {
	dir := filepath.Dir(path)
	if dir != "." {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return fmt.Errorf("create token file directory: %w", err)
		}
	}
	temp, err := os.CreateTemp(dir, ".tokens-*.tmp")
	if err != nil {
		return fmt.Errorf("create temporary token file: %w", err)
	}
	tempPath := temp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tempPath)
		}
	}()
	if err := temp.Chmod(0o600); err != nil {
		_ = temp.Close()
		return fmt.Errorf("set temporary token permissions: %w", err)
	}
	if err := writeAndSync(temp, data); err != nil {
		_ = temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return fmt.Errorf("close temporary token file: %w", err)
	}
	if err := os.Rename(tempPath, path); err != nil {
		return fmt.Errorf("replace token file %s: %w", path, err)
	}
	if err := syncDirectory(dir); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func writeAndSync(file *os.File, data []byte) error {
	if _, err := file.Write(data); err != nil {
		return fmt.Errorf("write token file: %w", err)
	}
	if err := file.Sync(); err != nil {
		return fmt.Errorf("sync token file: %w", err)
	}
	return nil
}

func syncDirectory(path string) error {
	dir, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("open token directory: %w", err)
	}
	defer dir.Close()
	if err := dir.Sync(); err != nil {
		return fmt.Errorf("sync token directory: %w", err)
	}
	return nil
}
