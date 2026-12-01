package capture

import (
	"go/parser"
	"go/token"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// TestImportsForbidAppCLISqliteAndCharm keeps production capture off the
// TUI, the command layer, the SQLite adapter and charm.land. Tests may open
// SQLite; they are not this boundary.
func TestImportsForbidAppCLISqliteAndCharm(t *testing.T) {
	paths, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	checked := 0
	for _, path := range paths {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatalf("parse %s: %v", path, err)
		}
		checked++
		for _, spec := range file.Imports {
			imported, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				t.Fatalf("%s: bad import %s", path, spec.Path.Value)
			}
			if why, bad := forbiddenCaptureImport(imported); bad {
				t.Errorf("%s imports %s: %s", path, imported, why)
			}
		}
	}
	if checked == 0 {
		t.Fatal("no production Go files checked")
	}
}

func forbiddenCaptureImport(path string) (string, bool) {
	if strings.Contains(path, "charm.land") {
		return "charm.land stays in the TUI", true
	}
	pkg := strings.TrimPrefix(path, "github.com/worxbend/twi/")
	switch {
	case pkg == "internal/app" || strings.HasPrefix(pkg, "internal/app/"):
		return "capture does not import the TUI", true
	case pkg == "internal/cli" || strings.HasPrefix(pkg, "internal/cli/"):
		return "capture does not import the command layer", true
	case pkg == "internal/history/sqlite" || strings.HasPrefix(pkg, "internal/history/sqlite/"):
		return "SQLite is wired by the composition root", true
	default:
		return "", false
	}
}
