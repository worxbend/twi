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
	pkgs         []string // packages the row governs
	allow        []string // internal packages they may import directly; nil means none
	denyExternal []string // stdlib or third-party packages they must not import
	transitive   bool     // also deny denyExternal when reached through internal imports
	why          string   // printed on failure
}

// testRule limits what the _test.go files of pkgs may import.
type testRule struct {
	pkgs []string
	deny []string
	why  string
}

var (
	uiLibs      = []string{"charm.land/...", "github.com/charmbracelet/..."}
	adapterLibs = []string{"modernc.org/...", "github.com/gempir/...", "github.com/coder/..."}
	// innerLayerDeny keeps UI toolkits and adapter libraries out of the
	// kernel and the application layer, directly or through an import.
	innerLayerDeny = slices.Concat(uiLibs, adapterLibs)

	kernel = []string{
		"internal/secret", "internal/textsafe", "internal/emoji", "internal/termtext",
		"internal/display", "internal/paths", "internal/privatefs", "internal/automation",
	}
	application = []string{
		"internal/chatservice", "internal/livechat", "internal/capture", "internal/producer",
		"internal/credentials", "internal/runtimeauth", "internal/runtimeapp", "internal/broadcast",
		"internal/history", "internal/history/replay", "internal/automation/fromtwitch",
	}
	presentation = []string{
		"internal/app/...", "internal/render", "internal/reveal", "internal/animation", "internal/theme",
	}
	adapters = []string{
		"internal/twitch/irc", "internal/twitch/helix", "internal/twitch/eventsub",
		"internal/storage", "internal/history/sqlite",
	}

	// appAllow omits internal/automation from the kernel: the published
	// record reaches the TUI through livechat and capture (T-095).
	appAllow = slices.Concat(slices.DeleteFunc(slices.Clone(kernel), func(p string) bool {
		return p == "internal/automation"
	}), []string{
		"internal/twitch", "internal/livechat", "internal/broadcast", "internal/capture",
		"internal/history", "internal/render", "internal/reveal", "internal/animation",
		"internal/theme", "internal/config", "internal/debuglog", "internal/assets", "internal/notify",
	})
	twitchAdapterAllow = []string{
		"internal/twitch", "internal/auth", "internal/secret", "internal/textsafe",
		"internal/twitch/jsonbody", "internal/twitch/eventstream", "internal/debuglog", "internal/sendquota",
	}
	cliAllow = slices.Concat(kernel, []string{"internal/twitch", "internal/auth"}, application, []string{
		"internal/app", "internal/theme", "internal/config", "internal/output",
		"internal/debuglog", "internal/doctor", "internal/notify",
	})
)

// productionRules encodes the "Allowed import edges" table of ADR 0011.
// Every package needs a row; an unlisted package fails.
var productionRules = []rule{
	{
		pkgs: slices.DeleteFunc(slices.Clone(kernel), func(p string) bool {
			return p == "internal/secret"
		}),
		denyExternal: innerLayerDeny, transitive: true,
		why: "ADR 0011 L0 kernel: stdlib (plus x/sys, uniseg) only, no internal imports",
	},
	{
		pkgs: []string{"internal/secret"}, allow: []string{"internal/textsafe"},
		denyExternal: innerLayerDeny, transitive: true,
		why: "ADR 0011 L0 kernel: secret imports only textsafe, which strips terminal controls " +
			"before RedactDisplay redacts (T-183)",
	},
	{
		pkgs: []string{"internal/twitch"}, allow: []string{"internal/secret"}, transitive: true,
		denyExternal: []string{"net", "net/http", "encoding/json", "os/exec", "database/sql", "github.com/gempir/..."},
		why: "ADR 0011 L1: render and app are written against this chat model; transport, wire " +
			"decoding and the twitch/irc|helix|eventsub adapters import it, never the reverse",
	},
	{
		pkgs: []string{"internal/auth"}, allow: []string{"internal/secret", "internal/textsafe", "internal/twitch/jsonbody"},
		why: "ADR 0011: auth holds identity values and the OAuth client; no application, UI or composition imports",
	},
	{
		pkgs: []string{"internal/chatservice"}, allow: []string{"internal/twitch"},
		denyExternal: innerLayerDeny, transitive: true,
		why: "ADR 0011 L2: the headless session runtime imports no UI, no adapters, and not livechat, capture or history",
	},
	{
		pkgs: []string{"internal/livechat"},
		allow: []string{
			"internal/twitch", "internal/chatservice", "internal/history", "internal/capture",
			"internal/automation", "internal/secret", "internal/debuglog",
		},
		denyExternal: innerLayerDeny, transitive: true,
		why: "ADR 0011 L2: livechat feeds the TUI but never imports UI packages, history/sqlite or Twitch adapters; " +
			"capture translates the events it records (T-097)",
	},
	{
		pkgs: []string{"internal/livechat/livechattest"}, allow: []string{"internal/livechat", "internal/twitch"},
		denyExternal: innerLayerDeny, transitive: true,
		why: "ADR 0011: the scripted livechat Source/Sender for app and cli tests; only tests import it",
	},
	{
		pkgs: []string{"internal/capture"},
		allow: []string{
			"internal/chatservice", "internal/history", "internal/automation",
			"internal/automation/fromtwitch", "internal/twitch",
		},
		// modernc.org/sqlite is reached through history until T-102 moves the
		// SQL into history/sqlite; T-102 restores innerLayerDeny here.
		denyExternal: slices.DeleteFunc(slices.Clone(innerLayerDeny), func(p string) bool {
			return p == "modernc.org/..."
		}),
		transitive: true,
		why:        "ADR 0011 L2: capture turns chatservice events into history writes; no UI, cli or adapters",
	},
	{
		pkgs: []string{"internal/producer"}, allow: []string{"internal/twitch", "internal/automation", "internal/textsafe"},
		denyExternal: innerLayerDeny, transitive: true,
		why: "ADR 0011 L2: the send use case reaches token refresh and send quotas through ports, never UI or cli",
	},
	{
		pkgs: []string{"internal/credentials"},
		allow: []string{
			"internal/auth", "internal/secret", "internal/storage", "internal/twitch", "internal/config",
		},
		denyExternal: innerLayerDeny, transitive: true,
		why: "ADR 0011 L2: credential use cases; storage and config are declared compromises (T-107)",
	},
	{
		pkgs:         []string{"internal/runtimeauth", "internal/runtimeapp"},
		allow:        []string{"internal/auth", "internal/secret", "internal/twitch", "internal/privatefs", "internal/paths"},
		denyExternal: innerLayerDeny, transitive: true,
		why: "ADR 0011 L2: token managers use auth types and privatefs locks under paths' state dir, never helix, jsonbody or sendquota",
	},
	{
		pkgs: []string{"internal/broadcast"}, allow: []string{"internal/twitch"},
		denyExternal: innerLayerDeny, transitive: true,
		why: "ADR 0011 L2: broadcast metadata types and ports over the twitch model only",
	},
	{
		pkgs: []string{"internal/history"}, allow: []string{"internal/automation", "internal/twitch", "internal/privatefs"},
		denyExternal: slices.Concat(innerLayerDeny, []string{"database/sql"}), transitive: true,
		why: "ADR 0011 L2: the history root holds domain values, ports, policy and cursor files; SQL belongs in history/sqlite",
	},
	{
		pkgs: []string{"internal/history/replay"}, allow: []string{"internal/history", "internal/automation"},
		denyExternal: innerLayerDeny, transitive: true,
		why: "ADR 0011 L2: replay reads through history ports, never the SQLite adapter",
	},
	{
		pkgs: []string{"internal/history/historytest"}, allow: []string{"internal/history", "internal/automation"},
		denyExternal: uiLibs, transitive: true, why: "ADR 0011: the in-memory history store and reader contract; only tests import it",
	},
	{
		pkgs:         []string{"internal/automation/fromtwitch"},
		allow:        []string{"internal/automation", "internal/twitch", "internal/textsafe"},
		denyExternal: innerLayerDeny, transitive: true,
		why: "ADR 0011 L2: pure translation from the twitch model to the published record",
	},
	{
		pkgs:  []string{"internal/history/sqlite"},
		allow: []string{"internal/history", "internal/automation", "internal/privatefs", "internal/paths"},
		why:   "ADR 0011 L3: the SQLite adapter implements history ports; no UI, cli or chatservice",
	},
	{
		pkgs: []string{"internal/doctor"},
		allow: []string{
			"internal/config", "internal/auth", "internal/storage", "internal/privatefs",
			"internal/paths", "internal/display", "internal/twitch", "internal/secret",
		},
		denyExternal: []string{"charm.land/..."}, transitive: true,
		why: "ADR 0011 L3: read-only diagnostics; validating settings must not link render, animation, theme or charm.land",
	},
	{
		pkgs:         []string{"internal/twitch/irc"},
		allow:        twitchAdapterAllow,
		denyExternal: []string{"net/http", "net/url"},
		why: "ADR 0011 L3 + NET-008: the IRC adapter speaks IRC only; " +
			"OAuth token refresh belongs to runtimeauth, never a second HTTP client here",
	},
	{
		pkgs:  []string{"internal/twitch/eventsub", "internal/twitch/helix"},
		allow: twitchAdapterAllow,
		why: "ADR 0011 L3: Twitch adapters translate wire formats into the twitch model; " +
			"no UI, application, config, storage, history or cli",
	},
	{
		pkgs: []string{"internal/twitch/adaptertest"}, allow: []string{"internal/twitch", "internal/textsafe"},
		why: "ADR 0012: adapter escape-test support asserts display safety over the twitch model; " +
			"only adapter tests import it",
	},
	{
		pkgs: []string{"internal/twitch/eventstream"}, allow: []string{"internal/twitch"},
		why: "ADR 0011 L3: the shared event sink depends on the twitch model only",
	},
	{
		pkgs: []string{"internal/twitch/jsonbody"},
		why:  "ADR 0011 L3: bounded JSON decoding imports nothing internal",
	},
	{
		pkgs: []string{"internal/storage"}, allow: []string{"internal/auth", "internal/secret", "internal/privatefs", "internal/paths"},
		why: "ADR 0011 L3: the credential file store imports no UI or application packages",
	},
	{
		pkgs: []string{"internal/storage/storagetest"}, allow: []string{"internal/storage", "internal/auth", "internal/secret"},
		why: "ADR 0011: credential-store fakes and the store contract test; only tests import it (ARCH-021)",
	},
	{
		pkgs: []string{"internal/auth/authtest", "internal/twitch/twitchtest"}, allow: []string{"internal/auth", "internal/twitch"},
		why: "ADR 0011: auth and twitch test doubles over their package's types; only tests import them (ARCH-021)",
	},
	{
		pkgs: []string{"internal/sendquota"}, allow: []string{"internal/twitch", "internal/privatefs", "internal/paths"},
		why: "ADR 0011 L3: cross-process send permits; no auth, UI or application packages",
	},
	{
		pkgs: []string{"internal/output"}, allow: []string{"internal/automation", "internal/textsafe"},
		why: "ADR 0011 L3: output encodes the published record only; the text format sanitises through textsafe",
	},
	{
		pkgs: []string{"internal/config"}, allow: []string{"internal/display", "internal/secret", "internal/privatefs", "internal/paths"},
		why: "ADR 0011 L3: config parses files and env; it imports no UI packages and, after T-121, not twitch",
	},
	{
		pkgs: []string{"internal/debuglog"}, allow: []string{"internal/secret", "internal/privatefs"},
		why: "ADR 0011 L3: the debug logger redacts through secret, not the OAuth package",
	},
	{
		pkgs: []string{"internal/notify"}, allow: []string{"internal/termtext", "internal/secret"},
		why: "ADR 0011 L3: notifiers use termtext and secret (redaction) only; no UI or application packages",
	},
	{
		pkgs: []string{"internal/assets"}, allow: []string{"internal/twitch"},
		why: "ADR 0011 L3: emote metadata over the twitch model; no UI, application or cli",
	},
	{
		pkgs: []string{"internal/theme"}, allow: []string{"internal/display"},
		why: "ADR 0011 L4: palettes and tokens; no app, render or cli",
	},
	{
		pkgs: []string{"internal/render"},
		allow: []string{
			"internal/twitch", "internal/theme", "internal/textsafe", "internal/emoji",
			"internal/termtext", "internal/display",
		},
		why: "ADR 0011 L4: render turns twitch messages into rows; it never imports animation, " +
			"reveal, app, application services, adapters or cli",
	},
	{
		pkgs: []string{"internal/reveal"}, allow: []string{"internal/render", "internal/display"},
		denyExternal: []string{"charm.land/bubbletea/..."},
		why:          "ADR 0011 L4: reveal sequencing has no app or Bubble Tea dependency",
	},
	{
		pkgs: []string{"internal/animation"}, allow: []string{"internal/theme", "internal/termtext", "internal/display"},
		denyExternal: []string{"charm.land/bubbletea/..."},
		why:          "ADR 0011 L4: animation is text effects only; no render, app or Bubble Tea",
	},
	{
		pkgs: []string{"internal/app/..."}, allow: appAllow,
		denyExternal: []string{"modernc.org/..."}, transitive: true,
		why: "ADR 0011 L4: the TUI consumes livechat, broadcast and capture ports; never cli, storage, " +
			"output, SQLite or Twitch adapters, and app/<sub> never imports app",
	},
	{
		pkgs: []string{"internal/cli"}, allow: cliAllow,
		why: "ADR 0011 L5: cli maps flags to application entry points; adapters are wired by bootstrap " +
			"(T-132), and cli never imports bootstrap",
	},
	{
		pkgs: []string{"internal/bootstrap"}, allow: []string{"internal/..."},
		why: "ADR 0011 L5: the composition root wires everything; nothing imports it except cmd/twi",
	},
	{
		pkgs: []string{"cmd/twi"}, allow: []string{"internal/cli", "internal/bootstrap"},
		why: "ADR 0011 L5: the entrypoint imports cli and bootstrap only",
	},
	{
		pkgs: []string{"internal/archtest"},
		why:  "archtest is test-only and imports nothing internal",
	},
}

// knownViolations lists production edges that break productionRules at
// b7702a9, each with the plan task that removes it (plan 3.4, ADR 0011).
// Remove an entry in the commit that removes its edge. Never add one to land
// a new edge: amend ADR 0011 and productionRules instead.
var knownViolations = map[string]string{
	"internal/cli -> internal/assets":               "T-132",
	"internal/cli -> internal/sendquota":            "T-132",
	"internal/cli -> internal/storage":              "T-132",
	"internal/cli -> internal/twitch/eventsub":      "T-132",
	"internal/cli -> internal/twitch/helix":         "T-132",
	"internal/cli -> internal/twitch/irc":           "T-132",
	"internal/config -> internal/theme":             "T-121",
	"internal/config -> internal/twitch":            "T-121",
	"internal/history -> database/sql":              "T-102",
	"internal/history -> internal/paths":            "T-102",
	"internal/history -> modernc.org/sqlite":        "T-102",
	"internal/producer -> internal/runtimeauth":     "T-110",
	"internal/producer -> internal/sendquota":       "T-110",
	"internal/runtimeauth -> internal/twitch/helix": "T-108",
	"internal/twitch -> internal/auth":              "T-120",

	// Allowed edges reaching SQLite only through history's T-102 entries (ADR 0011).
	"internal/history/replay -> internal/history": "T-102",
}

// testFileRules keep test fixtures inside their layer (ARCH-028).
var testFileRules = []testRule{
	{
		pkgs: presentation,
		deny: slices.Concat(adapters, adapterLibs, []string{"internal/cli"}),
		why:  "ARCH-028: presentation tests build fixtures from the twitch model or fakes, not from adapters",
	},
	{
		pkgs: application,
		deny: slices.Concat(presentation, uiLibs, []string{"internal/cli"}),
		why:  "ADR 0011 L2: application tests run without UI packages",
	},
}

// knownTestViolations lists test-file edges that break testFileRules today.
var knownTestViolations = map[string]string{
	"internal/app (test) -> internal/twitch/helix":                 "T-178",
	"internal/render (test) -> github.com/gempir/go-twitch-irc/v4": "T-178",
	"internal/render (test) -> internal/twitch/irc":                "T-178",
}

// knownFlockSites lists files outside internal/privatefs that still take
// file locks themselves (ARCH-022).
var knownFlockSites = map[string]string{}

var flockCall = regexp.MustCompile(`\b(unix|syscall)\.Flock\b`)

func TestImports(t *testing.T) {
	t.Parallel()
	graphs := loadGraphs(t)
	failRatchet(t, checkProduction(graphs.production, productionRules), knownViolations)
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

// TestImportsRuleEngine runs the checks on synthetic graphs, so a broken
// engine cannot pass silently against the real one.
func TestImportsRuleEngine(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		graph moduleGraph
		known map[string]string
		want  string
	}{
		{
			name:  "direct edge outside the allowlist fails with the rule's why",
			graph: moduleGraph{"internal/render": {"internal/cli"}},
			want:  "internal/render -> internal/cli: ADR 0011 L4: render turns twitch messages into rows",
		},
		{
			name: "transitive denial is charged to the direct edge",
			graph: moduleGraph{
				"internal/app":     {"internal/history"},
				"internal/history": {"modernc.org/sqlite"},
			},
			want: "internal/app -> internal/history reaches modernc.org/sqlite",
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
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			fresh, stale := ratchet(checkProduction(tt.graph, productionRules), tt.known)
			got := strings.Join(slices.Concat(messages(fresh), stale), "\n")
			if !strings.Contains(got, tt.want) {
				t.Errorf("findings:\n%s\nwant a finding containing %q", got, tt.want)
			}
		})
	}
	t.Run("allowed edge passes", func(t *testing.T) {
		t.Parallel()
		if found := checkProduction(moduleGraph{"internal/render": {"internal/twitch", "strings"}}, productionRules); len(found) != 0 {
			t.Errorf("unexpected findings: %v", messages(found))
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
		r, ok := ruleFor(pkg, rules)
		if !ok {
			found = append(found, finding{key: pkg, msg: pkg + ": no rule; add the package to " +
				"the ADR 0011 edge table and to productionRules"})
			continue
		}
		for _, imp := range graph[pkg] {
			found = append(found, r.checkEdge(pkg, imp, graph)...)
		}
	}
	return found
}

func (r rule) checkEdge(pkg, imp string, graph moduleGraph) []finding {
	edge := pkg + " -> " + imp
	var found []finding
	if isInternal(imp) && !matchesAny(r.allow, imp) {
		found = append(found, finding{key: edge, msg: edge + ": " + r.why})
	}
	reached := []string{imp}
	if r.transitive {
		reached = reachable(imp, graph)
	}
	for _, target := range reached {
		if isInternal(target) || !matchesAny(r.denyExternal, target) {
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

// ruleFor picks the rule naming pkg exactly, else the rule with the longest
// matching "x/..." pattern.
func ruleFor(pkg string, rules []rule) (rule, bool) {
	var best rule
	bestLen := -1
	for _, r := range rules {
		for _, pattern := range r.pkgs {
			if pattern == pkg {
				return r, true
			}
			if base, ok := strings.CutSuffix(pattern, "/..."); ok && matches(pattern, pkg) && len(base) > bestLen {
				best, bestLen = r, len(base)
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

func matches(pattern, pkg string) bool {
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
					"Flock; use privatefs.WithLock (ARCH-022)"})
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
