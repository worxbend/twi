package archtest

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// configImport is the package whose Config type the chat shell must not
// hold: it carries the Twitch tokens and the client secret. ADR 0011's app
// rows allow config for the UI preference types only, and the shell reads a
// config.ShellSettings, which holds no credential (ARCH-10).
const configImport = modulePrefix + "internal/config"

// TestShellNeverHoldsConfig fails when a non-test file under internal/app
// names config.Config, names a config function that returns one (Default,
// the Load functions) or dot-imports config.
func TestShellNeverHoldsConfig(t *testing.T) {
	t.Parallel()
	root, err := moduleRoot()
	if err != nil {
		t.Fatal(err)
	}
	carriers, err := configCarriers(root)
	if err != nil {
		t.Fatal(err)
	}
	var found []string
	err = filepath.WalkDir(filepath.Join(root, "internal", "app"), func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return skipTestdata(entry, err)
		}
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			return nil
		}
		rel, err := filepath.Rel(root, name)
		if err != nil {
			return err
		}
		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, name, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		found = append(found, configConfigSites(filepath.ToSlash(rel), fset, file, carriers)...)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, site := range found {
		t.Error(site + ": the chat shell takes config.ShellSettings (cfg.Shell()), never a config.Config, " +
			"which carries the credentials (ADR 0011, ARCH-10)")
	}
}

// configCarriers lists the names internal/config exports that hand out a
// Config: the type itself and every package function with a Config among
// its results, such as Default and the Load functions. It reads every
// non-test file, whatever its build constraint. internal/config hands a
// Config out through no exported var, field or method of another type, and
// the import rules keep the packages that return one (cli, bootstrap,
// doctor) out of app, so a shell file reaches a Config only through one of
// these names.
func configCarriers(root string) ([]string, error) {
	dir := filepath.Join(root, "internal", "config")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	carriers := []string{"Config"}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), filepath.Join(dir, name), nil, parser.SkipObjectResolution)
		if err != nil {
			return nil, err
		}
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if ok && fn.Recv == nil && fn.Name.IsExported() && fn.Type.Results != nil && namesConfig(fn.Type.Results) {
				carriers = append(carriers, fn.Name.Name)
			}
		}
	}
	return carriers, nil
}

// namesConfig reports whether node, from internal/config, names its own
// Config type; a qualified name such as irc.Config is another package's.
func namesConfig(node ast.Node) bool {
	found := false
	ast.Inspect(node, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.SelectorExpr:
			return false
		case *ast.Ident:
			found = found || n.Name == "Config"
		}
		return !found
	})
	return found
}

// configConfigSites lists each use in file of a carrier of internal/config,
// under whatever name file imports it, and each dot-import of it, whose
// unqualified names this check cannot attribute.
func configConfigSites(rel string, fset *token.FileSet, file *ast.File, carriers []string) []string {
	var names, sites []string
	for _, spec := range file.Imports {
		if imp, err := strconv.Unquote(spec.Path.Value); err != nil || imp != configImport {
			continue
		}
		switch {
		case spec.Name == nil:
			names = append(names, "config")
		case spec.Name.Name == ".":
			sites = append(sites, fmt.Sprintf("%s:%d: a dot-import of config", rel, fset.Position(spec.Pos()).Line))
		default:
			names = append(names, spec.Name.Name)
		}
	}
	if len(names) == 0 {
		return sites
	}
	ast.Inspect(file, func(node ast.Node) bool {
		selector, ok := node.(*ast.SelectorExpr)
		if !ok || !slices.Contains(carriers, selector.Sel.Name) {
			return true
		}
		if pkg, ok := selector.X.(*ast.Ident); ok && slices.Contains(names, pkg.Name) {
			sites = append(sites, fmt.Sprintf("%s:%d: %s.%s", rel, fset.Position(selector.Pos()).Line, pkg.Name, selector.Sel.Name))
		}
		return true
	})
	return sites
}

// TestConfigConfigSites runs the matcher, with the carriers of the real
// internal/config, on synthetic files, so a broken one cannot pass silently
// against the real tree.
func TestConfigConfigSites(t *testing.T) {
	t.Parallel()
	root, err := moduleRoot()
	if err != nil {
		t.Fatal(err)
	}
	carriers, err := configCarriers(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Default", "Load", "LoadWithDiagnostics", "LoadEnvOnly", "LoadFileOnly"} {
		if !slices.Contains(carriers, want) {
			t.Errorf("carriers = %q, missing %s", carriers, want)
		}
	}
	for _, tt := range []struct {
		name, src string
		want      int
	}{
		{name: "a parameter", want: 1, src: "package app\n\nimport \"" + configImport + "\"\n\nfunc f(cfg config.Config) {}\n"},
		{name: "a renamed import", want: 2, src: "package app\n\nimport c \"" + configImport + "\"\n\nvar x = c.Config{}\n\ntype s struct{ cfg *c.Config }\n"},
		{name: "config.Default", want: 1, src: "package app\n\nimport \"" + configImport + "\"\n\nvar x = config.Default()\n"},
		{name: "a Load function", want: 1, src: "package app\n\nimport \"" + configImport + "\"\n\nfunc f() { cfg, _ := config.Load(nil, config.Overrides{}); _ = cfg }\n"},
		{name: "a dot-import", want: 1, src: "package app\n\nimport . \"" + configImport + "\"\n\nvar x = Default()\n"},
		{name: "the shell settings", src: "package app\n\nimport \"" + configImport + "\"\n\nfunc f(s config.ShellSettings) {}\n"},
		{name: "another package's Config", src: "package app\n\nimport \"example.com/config\"\n\nfunc f(cfg config.Config) { _ = config.Default() }\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			fset := token.NewFileSet()
			file, err := parser.ParseFile(fset, "app.go", tt.src, parser.SkipObjectResolution)
			if err != nil {
				t.Fatal(err)
			}
			if got := configConfigSites("internal/app/app.go", fset, file, carriers); len(got) != tt.want {
				t.Fatalf("sites = %q, want %d", got, tt.want)
			}
		})
	}
}
