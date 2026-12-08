package architecture_test

import (
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

const module = "github.com/red-copilot/harness"

func TestCoreV6ImportsStdlibOnly(t *testing.T) {
	forEachSource(t, filepath.Join("..", "core", "v6"), func(t *testing.T, path string, imports []string) {
		for _, imported := range imports {
			if strings.Contains(imported, ".") {
				t.Fatalf("%s imports non-stdlib dependency %q", path, imported)
			}
		}
	})
}

func TestProtocolDependencyDirection(t *testing.T) {
	allowed := map[string]bool{
		module + "/core/v6": true,
	}
	forEachSource(t, filepath.Join("..", "platform", "protocol"), func(t *testing.T, path string, imports []string) {
		for _, imported := range imports {
			if !strings.Contains(imported, ".") || allowed[imported] {
				continue
			}
			t.Fatalf("%s imports forbidden dependency %q", path, imported)
		}
	})
}

func TestPlatformAdaptersDoNotImportLegacyOrControlPlanes(t *testing.T) {
	allowed := map[string]map[string]bool{
		filepath.Join("..", "platform", "store"): {
			module + "/core/v6":           true,
			module + "/platform/protocol": true,
		},
		filepath.Join("..", "platform", "store", "sqlite"): {
			module + "/core/v6":           true,
			module + "/platform/protocol": true,
			module + "/platform/store":    true,
			"modernc.org/sqlite":          true,
		},
		filepath.Join("..", "platform", "store", "conformance"): {
			module + "/core/v6":           true,
			module + "/platform/protocol": true,
			module + "/platform/store":    true,
		},
		filepath.Join("..", "platform", "server"): {
			module + "/core/v6":           true,
			module + "/platform/protocol": true,
			module + "/platform/store":    true,
			"gopkg.in/yaml.v3":            true,
		},
	}
	legacyForbidden := []string{
		module + "/engine",
		module + "/store",
		module + "/platform/server",
		module + "/platform/dispatch",
		module + "/internal",
	}
	for root, permitted := range allowed {
		forEachDirectSource(t, root, func(t *testing.T, path string, imports []string) {
			for _, imported := range imports {
				if (imported == module+"/core" || strings.HasPrefix(imported, module+"/core/")) && imported != module+"/core/v6" {
					t.Fatalf("%s imports forbidden legacy core dependency %q", path, imported)
				}
				for _, forbidden := range legacyForbidden {
					if imported == forbidden || strings.HasPrefix(imported, forbidden+"/") {
						t.Fatalf("%s imports forbidden legacy/control dependency %q", path, imported)
					}
				}
				if !strings.Contains(imported, ".") || permitted[imported] {
					continue
				}
				t.Fatalf("%s imports unexpected dependency %q", path, imported)
			}
		})
	}
}

func TestWorkerAndDomainDependencyDirection(t *testing.T) {
	allowed := map[string]map[string]bool{
		filepath.Join("..", "worker", "contract"): {
			module + "/core/v6": true,
		},
		filepath.Join("..", "worker", "process"): {
			module + "/worker/contract": true,
		},
		filepath.Join("..", "domains", "pentest"): {
			module + "/core/v6":         true,
			module + "/platform/domain": true,
		},
		filepath.Join("..", "platform", "domain"): {
			module + "/core/v6": true,
		},
		filepath.Join("..", "platform", "dispatch"): {
			module + "/core/v6":           true,
			module + "/platform/domain":   true,
			module + "/platform/protocol": true,
			module + "/platform/store":    true,
			module + "/worker/contract":   true,
		},
	}
	for root, permitted := range allowed {
		forEachDirectSource(t, root, func(t *testing.T, path string, imports []string) {
			for _, imported := range imports {
				if !strings.Contains(imported, ".") || permitted[imported] {
					continue
				}
				t.Fatalf("%s imports forbidden dependency %q", path, imported)
			}
		})
	}
}

func forEachDirectSource(t *testing.T, root string, check func(*testing.T, string, []string)) {
	t.Helper()
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".go") || strings.HasSuffix(entry.Name(), "_test.go") {
			continue
		}
		path := filepath.Join(root, entry.Name())
		checked++
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		imports := make([]string, 0, len(file.Imports))
		for _, spec := range file.Imports {
			imported, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				t.Fatal(err)
			}
			imports = append(imports, imported)
		}
		check(t, path, imports)
	}
	if checked == 0 {
		t.Fatalf("no Go sources inspected under %s", root)
	}
}

func forEachSource(t *testing.T, root string, check func(*testing.T, string, []string)) {
	t.Helper()
	checked := 0
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		checked++
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		imports := make([]string, 0, len(file.Imports))
		for _, spec := range file.Imports {
			imported, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				return err
			}
			imports = append(imports, imported)
		}
		check(t, path, imports)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if checked == 0 {
		t.Fatalf("no Go sources inspected under %s", root)
	}
}
