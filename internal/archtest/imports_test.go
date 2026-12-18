package archtest

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
)

// modulePrefix is stripped from module import paths, so rules and messages
// read "internal/render" rather than the full path.
const modulePrefix = "github.com/worxbend/twi/"

// rule is one row of the ADR 0011 allowed-edge table. Patterns are exact
// module-relative paths, or "x/..." for x and every package below it.
type rule struct {
	pkgs  []string // packages the row governs
	allow []string // internal packages they may import directly; nil means none
	// allowThirdParty is the row's "Third-party allowed" cell: the
	// third-party roots (first path element contains a dot) the governed
	// packages may import directly. nil means none; "..." means any.
	allowThirdParty []string
	denyExternal    []string // stdlib or third-party packages they must not import
	allowExternal   []string // exceptions to denyExternal, matched before it
	transitive      bool     // also deny denyExternal when reached through internal imports
	denyDirect      []string // third-party packages they must not import themselves, though an allowed import may
	why             string   // printed on failure
}

// testRule limits what the _test.go files of pkgs may import.
type testRule struct {
	pkgs []string
	deny []string
	why  string
}

var flockCall = regexp.MustCompile(`\b(unix|syscall)\.Flock\b`)

func TestImports(t *testing.T) {
	t.Parallel()
	graphs := loadGraphs(t)
	failRatchet(t, checkProduction(graphs.production, productionRules), knownViolations)
}

// TestImportAllowlistsAreUsed keeps productionRules as tight as the graph:
// an allow entry no governed package imports would let that edge land
// without a test failure or an ADR 0011 amendment.
func TestImportAllowlistsAreUsed(t *testing.T) {
	t.Parallel()
	graphs := loadGraphs(t)
	for _, msg := range unusedAllows(graphs.production, productionRules) {
		t.Error(msg)
	}
}

func TestTestFileImports(t *testing.T) {
	t.Parallel()
	graphs := loadGraphs(t)
	failRatchet(t, checkTestFiles(graphs.tests, testFileRules), knownTestViolations)
}

func TestNoProductionImportsOfTestSupport(t *testing.T) {
	t.Parallel()
	graphs := loadGraphs(t)
	for _, pkg := range sortedKeys(graphs.production) {
		for _, imp := range graphs.production[pkg] {
			if isInternal(imp) && strings.HasSuffix(path.Base(imp), "test") {
				t.Errorf("%s -> %s: production code must not import a test support package (ARCH-021)", pkg, imp)
			}
		}
	}
}

func TestOnlyPrivatefsCallsFlock(t *testing.T) {
	t.Parallel()
	root, err := moduleRoot()
	if err != nil {
		t.Fatal(err)
	}
	sites, err := flockSites(root)
	if err != nil {
		t.Fatal(err)
	}
	failRatchet(t, sites, knownFlockSites)
}

type importsRuleEngineCase struct {
	name  string
	graph moduleGraph
	// rules replaces productionRules and also runs the unused-allow check,
	// which a synthetic graph would fail for nearly every production row.
	rules []rule
	known map[string]string
	want  string // "" means no finding
}

var importsRuleEngineCases = []importsRuleEngineCase{
	{
		name:  "direct edge outside the allowlist fails with the rule's why",
		graph: moduleGraph{"internal/render": {"internal/cli"}},
		want:  "internal/render -> internal/cli: ADR 0011 L4: render turns twitch messages into rows",
	},
	{
		name: "transitive denial is charged to the direct edge",
		graph: moduleGraph{
			"internal/app":      {"internal/livechat"},
			"internal/livechat": {"modernc.org/sqlite"},
		},
		want: "internal/app -> internal/livechat reaches modernc.org/sqlite",
	},
	{
		name:  "package without a rule fails",
		graph: moduleGraph{"internal/unplanned": nil},
		want:  "internal/unplanned: no rule",
	},
	{
		name:  "allowlisted edge that no longer exists is stale",
		graph: moduleGraph{"internal/render": {"internal/twitch"}},
		known: map[string]string{"internal/render -> internal/cli": "T-000"},
		want:  `remove stale entry "internal/render -> internal/cli"`,
	},
	{
		name:  "allow entry no governed package imports is unused",
		graph: moduleGraph{"internal/a": {"internal/b"}, "internal/a/sub": {"internal/c"}},
		rules: []rule{{pkgs: []string{"internal/a/..."}, allow: []string{"internal/b", "internal/c", "internal/d"}}},
		want:  "remove allow internal/d from rule internal/a/...",
	},
	{
		name:  "allowed edge passes",
		graph: moduleGraph{"internal/render": {"internal/twitch", "strings"}},
	},
	{
		name:  "third-party root outside allowThirdParty fails",
		graph: moduleGraph{"internal/render": {"github.com/foo/bar"}},
		want:  "internal/render -> github.com/foo/bar: third-party root outside the rule's allowThirdParty",
	},
	{
		name:  "third-party root in allowThirdParty passes",
		graph: moduleGraph{"internal/termtext": {"github.com/charmbracelet/x/ansi"}},
	},
	{
		name:  "allowThirdParty ... allows every root",
		graph: moduleGraph{"internal/bootstrap": {"github.com/foo/bar"}},
	},
	{
		name: "cli reaches no adapter library through an import",
		graph: moduleGraph{
			"internal/cli": {"internal/x"},
			"internal/x":   {"github.com/gempir/go-twitch-irc/v4"},
		},
		want: "internal/cli -> internal/x reaches github.com/gempir/go-twitch-irc/v4",
	},
}

// TestImportsRuleEngine runs the checks on synthetic graphs, so a broken
// engine cannot pass silently against the real one.
func TestImportsRuleEngine(t *testing.T) {
	t.Parallel()
	for _, tt := range importsRuleEngineCases {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			rules := productionRules
			var unused []string
			if tt.rules != nil {
				rules = tt.rules
				unused = unusedAllows(tt.graph, rules)
			}
			fresh, stale := ratchet(checkProduction(tt.graph, rules), tt.known)
			got := strings.Join(slices.Concat(messages(fresh), stale, unused), "\n")
			if tt.want == "" && got != "" {
				t.Errorf("unexpected findings:\n%s", got)
			}
			if !strings.Contains(got, tt.want) {
				t.Errorf("findings:\n%s\nwant a finding containing %q", got, tt.want)
			}
		})
	}
	t.Run("allow entry any governed package imports is used", func(t *testing.T) {
		t.Parallel()
		graph := moduleGraph{"internal/a": {"internal/b"}, "internal/a/sub": {"internal/c"}}
		rules := []rule{{pkgs: []string{"internal/a/..."}, allow: []string{"internal/b", "internal/c", "internal/e/..."}}}
		if unused := unusedAllows(graph, rules); len(unused) != 0 {
			t.Errorf("unexpected findings: %v", unused)
		}
	})
	t.Run("each package pattern belongs to one rule", func(t *testing.T) {
		t.Parallel()
		seen := map[string]bool{}
		for _, r := range productionRules {
			for _, p := range r.pkgs {
				if seen[p] {
					t.Errorf("%s appears in more than one rule; the first would shadow the rest", p)
				}
				seen[p] = true
			}
		}
	})
}

// TestImportsRuleDenials covers the two third-party denials on the timeline
// rule: Bubble Tea is denied even through an allowed import, lipgloss only as
// the package's own import.
func TestImportsRuleDenials(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		graph moduleGraph
		want  string // "" means no finding
	}{
		{
			name:  "direct denial fails the edge",
			graph: moduleGraph{"internal/app/timeline": {"charm.land/lipgloss/v2"}},
			want:  "internal/app/timeline -> charm.land/lipgloss/v2: ADR 0011 L4: the timeline rules",
		},
		{
			name: "direct denial does not reach through an allowed edge",
			graph: moduleGraph{
				"internal/app/timeline": {"internal/render"},
				"internal/render":       {"charm.land/lipgloss/v2"},
			},
		},
		{
			name: "transitive denial reaches through an allowed edge",
			graph: moduleGraph{
				"internal/app/timeline": {"internal/render"},
				"internal/render":       {"charm.land/bubbletea/v2"},
			},
			want: "internal/app/timeline -> internal/render reaches charm.land/bubbletea/v2",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var got []string
			for _, f := range checkProduction(tt.graph, productionRules) {
				if strings.HasPrefix(f.key, "internal/app/timeline ") {
					got = append(got, f.msg)
				}
			}
			joined := strings.Join(got, "\n")
			if tt.want == "" && len(got) != 0 || !strings.Contains(joined, tt.want) {
				t.Errorf("timeline findings:\n%s\nwant %q", joined, tt.want)
			}
		})
	}
}

// TestImportsRuleAllowExternal covers the termtext row: x/ansi, and only
// x/ansi, is exempt from the UI-library denial every other kernel row keeps,
// and it is the one third-party root the row allows.
func TestImportsRuleAllowExternal(t *testing.T) {
	t.Parallel()
	tests := []struct {
		imp    string
		denied bool
	}{
		{imp: "github.com/charmbracelet/x/ansi"},
		{imp: "github.com/clipperhouse/displaywidth", denied: true},
		{imp: "github.com/charmbracelet/x/ansi/parser", denied: true},
		{imp: "github.com/charmbracelet/colorprofile", denied: true},
		{imp: "charm.land/lipgloss/v2", denied: true},
		{imp: "modernc.org/sqlite", denied: true},
		{imp: "internal/textsafe", denied: true},
	}
	for _, tt := range tests {
		found := checkProduction(moduleGraph{"internal/termtext": {tt.imp}}, productionRules)
		if denied := len(found) != 0; denied != tt.denied {
			t.Errorf("internal/termtext -> %s denied = %t, want %t %v", tt.imp, denied, tt.denied, messages(found))
		}
	}
	found := checkProduction(moduleGraph{"internal/emoji": {"github.com/charmbracelet/x/ansi"}}, productionRules)
	if len(found) == 0 {
		t.Error("internal/emoji -> github.com/charmbracelet/x/ansi passed; only termtext may import x/ansi")
	}
}

// TestImportsRuleUnicodeLibraries pins the ADR 0011 Unicode amendment:
// emoji and textsafe import no third-party package, and twitch/irc segments
// wire text with uax29 rather than uniseg.
func TestImportsRuleUnicodeLibraries(t *testing.T) {
	t.Parallel()
	tests := []struct {
		pkg, imp string
		denied   bool
	}{
		{"internal/emoji", "github.com/rivo/uniseg", true},
		{"internal/emoji", "github.com/clipperhouse/uax29/v2/graphemes", true},
		{"internal/textsafe", "github.com/rivo/uniseg", true},
		{"internal/twitch/irc", "github.com/rivo/uniseg", true},
		{"internal/twitch/irc", "github.com/clipperhouse/uax29/v2/graphemes", false},
	}
	for _, tt := range tests {
		found := checkProduction(moduleGraph{tt.pkg: {tt.imp}}, productionRules)
		if denied := len(found) != 0; denied != tt.denied {
			t.Errorf("%s -> %s denied = %t, want %t %v", tt.pkg, tt.imp, denied, tt.denied, messages(found))
		}
	}
}

// TestImportsRuleTwitchDeniesEveryJSONPackage pins the twitch row's JSON
// denial to the whole encoding/json tree: v1, json/v2 and jsontext. Wire
// decoding belongs to the adapters.
func TestImportsRuleTwitchDeniesEveryJSONPackage(t *testing.T) {
	t.Parallel()
	for _, imp := range []string{"encoding/json", "encoding/json/v2", "encoding/json/jsontext"} {
		found := checkProduction(moduleGraph{"internal/twitch": {imp}}, productionRules)
		if len(found) == 0 {
			t.Errorf("internal/twitch -> %s passed; the twitch row denies every encoding/json package", imp)
		}
	}
}

// moduleGraph maps a module package to its sorted direct imports. Module
// paths are module-relative; stdlib and third-party paths are unchanged.
type moduleGraph map[string][]string

type importGraphs struct {
	production moduleGraph // non-test files
	tests      moduleGraph // _test.go files, in-package and external
}

// finding is one rule break. key is what the ratchet allowlists match.
type finding struct {
	key string
	msg string
}

func checkProduction(graph moduleGraph, rules []rule) []finding {
	var found []finding
	for _, pkg := range sortedKeys(graph) {
		i, ok := ruleFor(pkg, rules)
		if !ok {
			found = append(found, finding{key: pkg, msg: pkg + ": no rule; add the package to " +
				"the ADR 0011 edge table and to productionRules"})
			continue
		}
		for _, imp := range graph[pkg] {
			found = append(found, rules[i].checkEdge(pkg, imp, graph)...)
		}
	}
	return found
}

// unusedAllows reports each exact allow entry that no package its rule
// governs imports directly. "x/..." entries grant a subtree and are skipped.
func unusedAllows(graph moduleGraph, rules []rule) []string {
	imported := make([]map[string]bool, len(rules))
	for pkg, imports := range graph {
		i, ok := ruleFor(pkg, rules)
		if !ok {
			continue
		}
		if imported[i] == nil {
			imported[i] = map[string]bool{}
		}
		for _, imp := range imports {
			imported[i][imp] = true
		}
	}
	var msgs []string
	for i, r := range rules {
		for _, allowed := range r.allow {
			if !strings.HasSuffix(allowed, "/...") && !imported[i][allowed] {
				msgs = append(msgs, fmt.Sprintf("remove allow %s from rule %s: no package the rule governs "+
					"imports it, so the edge could land without an ADR 0011 amendment",
					allowed, strings.Join(r.pkgs, ", ")))
			}
		}
	}
	return msgs
}

func (r rule) checkEdge(pkg, imp string, graph moduleGraph) []finding {
	edge := pkg + " -> " + imp
	var found []finding
	if isInternal(imp) && !matchesAny(r.allow, imp) || matchesAny(r.denyDirect, imp) {
		found = append(found, finding{key: edge, msg: edge + ": " + r.why})
	}
	if isThirdParty(imp) && !matchesAny(r.allowThirdParty, imp) {
		found = append(found, finding{key: edge, msg: edge + ": third-party root outside the rule's " +
			"allowThirdParty, the ADR 0011 \"Third-party allowed\" cell; " + r.why})
	}
	reached := []string{imp}
	if r.transitive {
		reached = reachable(imp, graph)
	}
	for _, target := range reached {
		if isInternal(target) || !matchesAny(r.denyExternal, target) || matchesAny(r.allowExternal, target) {
			continue
		}
		msg := edge + ": " + r.why
		if target != imp {
			msg = edge + " reaches " + target + ": " + r.why
		}
		found = append(found, finding{key: edge, msg: msg})
	}
	return found
}

func checkTestFiles(graph moduleGraph, rules []testRule) []finding {
	var found []finding
	for _, pkg := range sortedKeys(graph) {
		for _, r := range rules {
			if !matchesAny(r.pkgs, pkg) {
				continue
			}
			for _, imp := range graph[pkg] {
				if matchesAny(r.deny, imp) {
					edge := pkg + " (test) -> " + imp
					found = append(found, finding{key: edge, msg: edge + ": " + r.why})
				}
			}
		}
	}
	return found
}

// ruleFor returns the index of the rule naming pkg exactly, else of the rule
// with the longest matching "x/..." pattern.
func ruleFor(pkg string, rules []rule) (int, bool) {
	best, bestLen := -1, -1
	for i, r := range rules {
		for _, pattern := range r.pkgs {
			if pattern == pkg {
				return i, true
			}
			if base, ok := strings.CutSuffix(pattern, "/..."); ok && matches(pattern, pkg) && len(base) > bestLen {
				best, bestLen = i, len(base)
			}
		}
	}
	return best, bestLen >= 0
}

// reachable returns from plus every package it reaches through module
// packages. Stdlib and third-party packages are leaves.
func reachable(from string, graph moduleGraph) []string {
	seen := map[string]bool{from: true}
	queue := []string{from}
	for len(queue) > 0 {
		next := queue[0]
		queue = queue[1:]
		for _, imp := range graph[next] {
			if !seen[imp] {
				seen[imp] = true
				queue = append(queue, imp)
			}
		}
	}
	return sortedKeys(seen)
}

// ratchet splits findings into those no allowlist entry covers and the
// entries no finding uses any more.
func ratchet(found []finding, known map[string]string) (fresh []finding, stale []string) {
	used := map[string]bool{}
	for _, f := range found {
		if _, ok := known[f.key]; ok {
			used[f.key] = true
			continue
		}
		fresh = append(fresh, f)
	}
	for _, key := range sortedKeys(known) {
		if !used[key] {
			stale = append(stale, fmt.Sprintf("remove stale entry %q from the allowlist: it no longer "+
				"breaks a rule (fixed by %s)", key, known[key]))
		}
	}
	return fresh, stale
}

func failRatchet(t *testing.T, found []finding, known map[string]string) {
	t.Helper()
	fresh, stale := ratchet(found, known)
	for _, msg := range slices.Concat(messages(fresh), stale) {
		t.Error(msg)
	}
}

func messages(found []finding) []string {
	msgs := make([]string, 0, len(found))
	for _, f := range found {
		msgs = append(msgs, f.msg)
	}
	return msgs
}

// matches reports whether pattern names pkg: exactly, as "x/..." for x and
// every package below it, or as "..." for every path.
func matches(pattern, pkg string) bool {
	if pattern == "..." {
		return true
	}
	if base, ok := strings.CutSuffix(pattern, "/..."); ok {
		return pkg == base || strings.HasPrefix(pkg, base+"/")
	}
	return pkg == pattern
}

func matchesAny(patterns []string, pkg string) bool {
	return slices.ContainsFunc(patterns, func(pattern string) bool { return matches(pattern, pkg) })
}

func isInternal(pkg string) bool {
	return strings.HasPrefix(pkg, "internal/") || strings.HasPrefix(pkg, "cmd/")
}

// isThirdParty reports whether pkg is outside the module and the standard
// library: its first path element contains a dot, as in golang.org/x/term.
func isThirdParty(pkg string) bool {
	first, _, _ := strings.Cut(pkg, "/")
	return strings.Contains(first, ".")
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// flockSites returns one finding per non-test file outside internal/privatefs
// that calls unix.Flock or syscall.Flock.
func flockSites(root string) ([]finding, error) {
	var found []finding
	for _, dir := range []string{"internal", "cmd"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(file string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() {
				return skipTestdata(entry, err)
			}
			rel, err := filepath.Rel(root, file)
			if err != nil {
				return err
			}
			rel = filepath.ToSlash(rel)
			if !strings.HasSuffix(rel, ".go") || strings.HasSuffix(rel, "_test.go") ||
				strings.HasPrefix(rel, "internal/privatefs/") {
				return nil
			}
			src, err := os.ReadFile(file)
			if err != nil {
				return err
			}
			if flockCall.Match(src) {
				found = append(found, finding{key: rel, msg: rel + ": only internal/privatefs may call " +
					"Flock; use privatefs.Lock or TryLock (ARCH-022)"})
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return found, nil
}

func skipTestdata(entry fs.DirEntry, err error) error {
	if err != nil {
		return err
	}
	if entry.Name() == "testdata" {
		return filepath.SkipDir
	}
	return nil
}

// listedPackage is the subset of `go list -json` output the rules need.
type listedPackage struct {
	ImportPath   string
	Dir          string
	GoFiles      []string
	TestGoFiles  []string
	XTestGoFiles []string
	Imports      []string
	TestImports  []string
	XTestImports []string
}

var listModule = sync.OnceValues(func() (importGraphs, error) {
	root, err := moduleRoot()
	if err != nil {
		return importGraphs{}, err
	}
	// -e keeps listing when the graph has an error such as an import cycle,
	// so a forbidden edge is reported by its rule, not as a go list failure.
	cmd := exec.Command("go", "list", "-e",
		"-json=ImportPath,Dir,GoFiles,TestGoFiles,XTestGoFiles,Imports,TestImports,XTestImports", "./...")
	cmd.Dir = root
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return importGraphs{}, fmt.Errorf("go list ./...: %w\n%s", err, stderr.String())
	}
	listed, err := decodePackages(out)
	if err != nil {
		return importGraphs{}, err
	}
	if err := statSources(root, listed); err != nil {
		return importGraphs{}, err
	}
	return graphsOf(listed), nil
})

// statSources stats every directory and Go file go list read. go test caches
// a result by the files the test touched, and go list runs in a subprocess,
// so without this an edited import could replay a stale pass.
func statSources(root string, listed []listedPackage) error {
	paths := []string{filepath.Join(root, "internal"), filepath.Join(root, "cmd")}
	for _, p := range listed {
		paths = append(paths, p.Dir)
		for _, name := range slices.Concat(p.GoFiles, p.TestGoFiles, p.XTestGoFiles) {
			paths = append(paths, filepath.Join(p.Dir, name))
		}
	}
	for _, p := range paths {
		if _, err := os.Stat(p); err != nil {
			return err
		}
	}
	return nil
}

func loadGraphs(t *testing.T) importGraphs {
	t.Helper()
	graphs, err := listModule()
	if err != nil {
		t.Fatal(err)
	}
	if len(graphs.production) == 0 {
		t.Fatal("go list returned no packages; the rules would pass vacuously")
	}
	return graphs
}

func decodePackages(out []byte) ([]listedPackage, error) {
	var packages []listedPackage
	decoder := json.NewDecoder(bytes.NewReader(out))
	for {
		var listed listedPackage
		err := decoder.Decode(&listed)
		if errors.Is(err, io.EOF) {
			return packages, nil
		}
		if err != nil {
			return nil, fmt.Errorf("decode go list output: %w", err)
		}
		packages = append(packages, listed)
	}
}

func graphsOf(listed []listedPackage) importGraphs {
	graphs := importGraphs{production: moduleGraph{}, tests: moduleGraph{}}
	for _, p := range listed {
		pkg := strings.TrimPrefix(p.ImportPath, modulePrefix)
		graphs.production[pkg] = trimModule(p.Imports, pkg)
		graphs.tests[pkg] = trimModule(slices.Concat(p.TestImports, p.XTestImports), pkg)
	}
	return graphs
}

// trimModule returns imports sorted, deduplicated, module-relative and
// without self, which external test packages list.
func trimModule(imports []string, self string) []string {
	trimmed := make([]string, 0, len(imports))
	for _, imp := range imports {
		if imp = strings.TrimPrefix(imp, modulePrefix); imp != self {
			trimmed = append(trimmed, imp)
		}
	}
	slices.Sort(trimmed)
	return slices.Compact(trimmed)
}

// moduleRoot walks up from the test's working directory to go.mod.
func moduleRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", errors.New("go.mod not found above the test directory")
		}
		dir = parent
	}
}
