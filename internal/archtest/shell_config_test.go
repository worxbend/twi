package archtest

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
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
// names config.Config.
func TestShellNeverHoldsConfig(t *testing.T) {
	t.Parallel()
	root, err := moduleRoot()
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
		file, err := parser.ParseFile(token.NewFileSet(), name, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		found = append(found, configConfigSites(filepath.ToSlash(rel), file)...)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, site := range found {
		t.Error(site + ": the chat shell takes config.ShellSettings (cfg.Shell()), never config.Config, " +
			"which carries the credentials (ADR 0011, ARCH-10)")
	}
}

// configConfigSites lists each reference to config.Config in file, under
// whatever name file imports internal/config.
func configConfigSites(rel string, file *ast.File) []string {
	var names []string
	for _, spec := range file.Imports {
		if imp, err := strconv.Unquote(spec.Path.Value); err != nil || imp != configImport {
			continue
		}
		name := "config"
		if spec.Name != nil {
			name = spec.Name.Name
		}
		names = append(names, name)
	}
	if len(names) == 0 {
		return nil
	}
	var sites []string
	ast.Inspect(file, func(node ast.Node) bool {
		selector, ok := node.(*ast.SelectorExpr)
		if !ok || selector.Sel.Name != "Config" {
			return true
		}
		if pkg, ok := selector.X.(*ast.Ident); ok && slices.Contains(names, pkg.Name) {
			sites = append(sites, fmt.Sprintf("%s: %s.Config", rel, pkg.Name))
		}
		return true
	})
	return sites
}

// TestConfigConfigSites runs the matcher on synthetic files, so a broken one
// cannot pass silently against the real tree.
func TestConfigConfigSites(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, src string
		want      int
	}{
		{name: "a parameter", want: 1, src: "package app\n\nimport \"" + configImport + "\"\n\nfunc f(cfg config.Config) {}\n"},
		{name: "a renamed import", want: 2, src: "package app\n\nimport c \"" + configImport + "\"\n\nvar x = c.Config{}\n\ntype s struct{ cfg *c.Config }\n"},
		{name: "the shell settings", src: "package app\n\nimport \"" + configImport + "\"\n\nfunc f(s config.ShellSettings) {}\n"},
		{name: "another package's Config", src: "package app\n\nimport \"example.com/config\"\n\nfunc f(cfg config.Config) {}\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			file, err := parser.ParseFile(token.NewFileSet(), "app.go", tt.src, parser.SkipObjectResolution)
			if err != nil {
				t.Fatal(err)
			}
			if got := configConfigSites("internal/app/app.go", file); len(got) != tt.want {
				t.Fatalf("sites = %q, want %d", got, tt.want)
			}
		})
	}
}
