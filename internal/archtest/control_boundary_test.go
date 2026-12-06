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

// TestControlPlaneDoesNotWriteJournalDirectly keeps the HTTP/workbench control
// plane on the Runner boundary. The sole exception is sealed interruption,
// which is an explicitly audited method on the bridge and is tested separately.
func TestControlPlaneDoesNotWriteJournalDirectly(t *testing.T) {
	root := repoRoot(t)
	forbidden := map[string]bool{"Create": true, "Append": true, "Finalize": true, "UpdateRun": true}
	for _, pkg := range []string{"internal/api", "internal/workbench"} {
		err := filepath.WalkDir(filepath.Join(root, pkg), func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
			if err != nil {
				return err
			}
			rel, _ := filepath.Rel(root, path)
			ast.Inspect(file, func(node ast.Node) bool {
				if sel, ok := node.(*ast.SelectorExpr); ok && forbidden[sel.Sel.Name] {
					t.Errorf("%s calls forbidden journal write method %s", rel, sel.Sel.Name)
				}
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}
