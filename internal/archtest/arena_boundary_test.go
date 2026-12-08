package archtest

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
)

// platformNames are the arenas this project has actually connected to. If one
// of them appears inside the kernel, a competition has leaked into the trust
// boundary and the next platform will need a code change.
var platformNames = []string{"tsecbench", "realworldctf", "cyberarena", "aliyun", "xz.aliyun"}

// walkGoFiles parses every non-test Go file under dir, including subpackages.
// It fails when it finds nothing: a boundary test that walks an empty tree
// passes for the wrong reason and stops protecting anything.
func walkGoFiles(t *testing.T, root, dir string, visit func(rel string, file *ast.File)) {
	t.Helper()
	base := filepath.Join(root, dir)
	visited := 0
	err := filepath.WalkDir(base, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		file, parseErr := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if parseErr != nil {
			return parseErr
		}
		rel, _ := filepath.Rel(root, path)
		visited++
		visit(rel, file)
		return nil
	})
	if err != nil {
		t.Fatalf("walk %s: %v", dir, err)
	}
	if visited == 0 {
		t.Fatalf("no Go files under %s; the check would pass vacuously", dir)
	}
}

// TestKernelDoesNotImportAnArenaAdapter keeps platform differences flowing
// inwards as data. The moment core or engine imports an adapter, the kernel
// starts depending on where the tasks came from.
func TestKernelDoesNotImportAnArenaAdapter(t *testing.T) {
	root := repoRoot(t)
	for _, pkg := range []string{"core", "engine"} {
		walkGoFiles(t, root, pkg, func(rel string, file *ast.File) {
			for _, imported := range file.Imports {
				path := strings.Trim(imported.Path.Value, `"`)
				if strings.Contains(path, "internal/arena") {
					t.Errorf("%s imports %s; the kernel must not know which arena produced the task", rel, path)
				}
			}
		})
	}
}

// TestArenaAdaptersDoNotImportTheKernel is what makes "a new platform is a
// YAML file" true: an adapter that cannot reach core or engine can only ever
// describe a platform.
func TestArenaAdaptersDoNotImportTheKernel(t *testing.T) {
	root := repoRoot(t)
	walkGoFiles(t, root, "internal/arena", func(rel string, file *ast.File) {
		for _, imported := range file.Imports {
			path := strings.Trim(imported.Path.Value, `"`)
			if path == "github.com/red-copilot/harness/core" ||
				strings.HasPrefix(path, "github.com/red-copilot/harness/core/") ||
				path == "github.com/red-copilot/harness/engine" ||
				strings.HasPrefix(path, "github.com/red-copilot/harness/engine/") {
				t.Errorf("%s imports %s; arena adapters must stay independent of the kernel", rel, path)
			}
		}
	})
}

// TestNoPlatformNamesInTheKernel fails on string literals only: a comment that
// mentions a competition is documentation, but a literal becomes behaviour.
func TestNoPlatformNamesInTheKernel(t *testing.T) {
	root := repoRoot(t)
	for _, pkg := range []string{"core", "engine"} {
		walkGoFiles(t, root, pkg, func(rel string, file *ast.File) {
			ast.Inspect(file, func(node ast.Node) bool {
				literal, ok := node.(*ast.BasicLit)
				if !ok || literal.Kind != token.STRING {
					return true
				}
				lower := strings.ToLower(literal.Value)
				for _, name := range platformNames {
					if strings.Contains(lower, name) {
						t.Errorf("%s mentions platform %q in a literal; that belongs in arena config", rel, name)
					}
				}
				return true
			})
		})
	}
}
