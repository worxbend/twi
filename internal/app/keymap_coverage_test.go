package app

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/worxbend/twi/internal/app/widget"
)

// bindingForKeys finds an entry of the widget.KeyBindings table by its Keys value -
// the exact string the table uses, such as "ctrl+e" or "1-4". It lives here
// because the coverage tests below are the only thing that looks a binding up
// this way; the shell itself dispatches on the key, never on the table.
func bindingForKeys(keys string) (widget.KeyBinding, bool) {
	for _, binding := range widget.KeyBindings {
		if binding.Keys == keys {
			return binding, true
		}
	}
	return widget.KeyBinding{}, false
}

// ctrlKeyPattern finds the native v2 control-key names the model handles.
var ctrlKeyPattern = regexp.MustCompile(`"ctrl\+([a-z])"`)

// TestEveryHandledCtrlKeyIsDocumented is the guard that would have caught the
// drift this table exists to prevent.
//
// Key handling, the help footer, the expanded help, and the command palette
// were four separately maintained things. ctrl+e opens the emote picker --
// used dozens of times a session -- and had fallen out of every documented
// surface, discoverable only by reading the README. Scanning the source for
// handled keys and comparing against the table catches the next one.
func TestEveryHandledCtrlKeyIsDocumented(t *testing.T) {
	// Keys handled only inside a modal that documents itself on screen, or
	// that are standard text-editing bindings within an input.
	exempt := map[string]bool{
		"ctrl+h": true, // category picker: backspace alias
		"ctrl+u": true, // input: clear line
	}

	documented := documentedKeys()
	seen := map[string]string{}
	for _, dir := range []string{".", "widget"} {
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range entries {
			name := entry.Name()
			if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
				continue
			}
			path := filepath.Join(dir, name)
			source, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			for _, match := range ctrlKeyPattern.FindAllStringSubmatch(string(source), -1) {
				key := "ctrl+" + strings.ToLower(match[1])
				if _, ok := seen[key]; !ok {
					seen[key] = path
				}
			}
		}
	}
	if len(seen) == 0 {
		t.Fatal("found no control-key handlers; the scan is broken, not the keymap")
	}

	for key, file := range seen {
		if exempt[key] || documented[key] {
			continue
		}
		t.Errorf("%s is handled in %s but is not in widget.KeyBindings, so it appears in no help surface", key, file)
	}
}

// TestCompactFooterOnlyNamesDocumentedKeys keeps the short footer from
// advertising a binding the table no longer has.
func TestCompactFooterOnlyNamesDocumentedKeys(t *testing.T) {
	for _, entry := range widget.CompactFooter {
		if _, ok := bindingForKeys(entry.Keys); !ok {
			t.Errorf("compact footer names %q, which is not in widget.KeyBindings", entry.Keys)
		}
	}
}

// TestExpandedHelpCoversEveryBinding makes the table the thing that is
// rendered, rather than a list that happens to sit beside the rendering.
func TestExpandedHelpCoversEveryBinding(t *testing.T) {
	rendered := strings.Join([]string{
		widget.HelpGroupLine(widget.KeyGroupChat),
		widget.HelpGroupLine(widget.KeyGroupChannels),
		widget.HelpGroupLine(widget.KeyGroupView),
		widget.HelpGroupLine(widget.KeyGroupDisplay),
		widget.HelpGroupLine(widget.KeyGroupSession),
	}, "\n")

	for _, binding := range widget.KeyBindings {
		// A surface's own bindings reach the footer shown while it has the
		// keys instead (FEAT-024).
		surface := rendered
		if binding.Context != widget.KeyContextGlobal {
			surface = widget.ContextHelpLine(binding.Context)
		}
		if !strings.Contains(surface, binding.Keys) {
			t.Errorf("binding %q is in the table but reaches no help surface", binding.Keys)
		}
	}
}

// caseLinePattern finds the case clauses of a key switch, and casedKeyPattern
// the key names ("pgup") and runes ('x') a clause lists.
var (
	caseLinePattern = regexp.MustCompile(`(?m)^\s*case (.+):\s*$`)
	casedKeyPattern = regexp.MustCompile(`"([^"]+)"|'(.)'`)
)

// TestEveryContextualKeyIsDocumented extends the ctrl-key guard to the
// surfaces with keys of their own (FEAT-024). The sidebar's j/k/l/h/x/d and
// the Stream Info tab's ctrl+s were handled but named by no help surface.
// Every key a surface's handler switches on must now be in widget.KeyBindings under
// that surface's context, so its footer names it.
func TestEveryContextualKeyIsDocumented(t *testing.T) {
	// The arrows move in every list and the editing keys work in every input,
	// so neither needs a footer entry.
	exempt := map[string]bool{
		"up": true, "down": true, "left": true, "right": true,
		"backspace": true, "ctrl+h": true, "ctrl+u": true, "space": true,
	}
	// Bubble Tea names the page-down key "pgdown"; the help writes "pgdn".
	labels := map[string]string{"pgdown": "pgdn"}
	surfaces := []struct {
		file    string
		context widget.KeyContext
	}{
		{file: "sidebar.go", context: widget.KeyContextSidebar},
		{file: "stream_info_state.go", context: widget.KeyContextStreamInfo},
		{file: "widget/filter_list.go", context: widget.KeyContextPicker},
	}
	for _, surface := range surfaces {
		source, err := os.ReadFile(surface.file)
		if err != nil {
			t.Fatal(err)
		}
		documented := documentedKeysIn(surface.context)
		found := 0
		for _, clause := range caseLinePattern.FindAllStringSubmatch(string(source), -1) {
			for _, match := range casedKeyPattern.FindAllStringSubmatch(clause[1], -1) {
				found++
				key := match[1] + match[2]
				if label, ok := labels[key]; ok {
					key = label
				}
				if !exempt[key] && !documented[key] {
					t.Errorf("%s handles %q, but widget.KeyBindings has no such key in its context", surface.file, key)
				}
			}
		}
		if found == 0 {
			t.Errorf("found no handled keys in %s; the scan is broken, not the keymap", surface.file)
		}
	}
}

// documentedKeysIn reports every key named by the bindings of one context.
func documentedKeysIn(context widget.KeyContext) map[string]bool {
	keys := map[string]bool{}
	for _, binding := range widget.KeyBindings {
		if binding.Context != context {
			continue
		}
		for key := range strings.SplitSeq(binding.Keys, "/") {
			keys[strings.TrimSpace(key)] = true
		}
	}
	return keys
}

// TestEmotePickerKeyIsDiscoverable pins the specific regression by name.
func TestEmotePickerKeyIsDiscoverable(t *testing.T) {
	if !documentedKeys()["ctrl+e"] {
		t.Fatal("ctrl+e (emote picker) is undocumented again")
	}
	if !strings.Contains(widget.CompactHelpLine(), "ctrl+e") {
		t.Fatal("ctrl+e is missing from the compact footer")
	}
	if !strings.Contains(widget.HelpGroupLine(widget.KeyGroupChat), "ctrl+e") {
		t.Fatal("ctrl+e is missing from the expanded help")
	}
}

// TestCommandPaletteReachesEveryDisplayKey covers the discoverability gap the
// palette had: the emote picker, the theme page and all four display toggles
// were reachable only by already knowing the key, which is the one situation
// a command palette exists to fix.
func TestCommandPaletteReachesEveryDisplayKey(t *testing.T) {
	model := chatModelWithMessages(t, 3, nil)
	var shortcuts []string
	for _, command := range commandPaletteCommands(model) {
		shortcuts = append(shortcuts, command.shortcut)
	}
	joined := strings.Join(shortcuts, " ")

	for _, key := range []string{"ctrl+e", "ctrl+t", "ctrl+g", "ctrl+b", "ctrl+y", "ctrl+n"} {
		if !strings.Contains(joined, key) {
			t.Errorf("%s has no command palette entry, so it is discoverable only by already knowing it", key)
		}
	}
}

// TestPaletteShortcutsAreDocumented keeps the palette's shortcut column from
// naming a binding the keymap does not have. Every command row must show a
// shortcut, and each key of a composite label ("q / ctrl+c") must be in
// widget.KeyBindings. Channel rows are the only exemption: their column shows the
// channel ("#name", or "active"), not a key.
func TestPaletteShortcutsAreDocumented(t *testing.T) {
	model := chatModelWithMessages(t, 1, nil)
	documented := documentedKeys()
	for _, command := range commandPaletteCommands(model) {
		if command.channel != "" {
			continue
		}
		for key := range strings.SplitSeq(command.shortcut, " / ") {
			if !documented[key] {
				t.Errorf("palette entry %q advertises %q, which is not in widget.KeyBindings", command.title, key)
			}
		}
	}
}

// TestEveryLeaderChordIsDocumented keeps the in-app help honest about the
// space-leader bindings.
//
// The leader chord is the least discoverable input twi has: nothing on screen
// hints that space is a prefix, so a binding missing from the help is a
// feature nobody finds. `space a`, which shows and hides the activity column,
// had fallen out of the developer documentation exactly that way.
func TestEveryLeaderChordIsDocumented(t *testing.T) {
	chords := map[rune]string{
		leaderSidebarRune:       "channel sidebar",
		leaderChannelPickerRune: "open channel",
		leaderCloseChannelRune:  "close channel",
		leaderInspectRune:       "inspect",
		leaderActivityRune:      "activity column",
	}

	documented := documentedKeys()
	for chord, what := range chords {
		key := "space " + string(chord)
		if !documented[key] {
			t.Errorf("leader chord %q (%s) is not in widget.KeyBindings, so the help never mentions it", key, what)
		}
	}
}

// TestPaneSizingKeysAreDocumented covers the other half of the pane controls,
// which are ordinary runes rather than a chord but equally easy to omit.
func TestPaneSizingKeysAreDocumented(t *testing.T) {
	documented := documentedKeys()
	for _, key := range []string{"<", ">", "="} {
		if !documented[key] {
			t.Errorf("pane key %q is handled but not documented in widget.KeyBindings", key)
		}
	}
}
