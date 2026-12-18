package widget

import (
	"testing"

	"github.com/worxbend/twi/internal/theme"
)

// TestKeyBindingForFindsTheTableEntry pins the lookup the sidebar footer
// reads its hint from.
func TestKeyBindingForFindsTheTableEntry(t *testing.T) {
	binding, ok := KeyBindingFor("space c")
	if !ok || binding.Description != "open channel" {
		t.Fatalf("space c = %+v, %v; want the open channel binding", binding, ok)
	}
	if _, ok := KeyBindingFor("space z"); ok {
		t.Fatal("an unbound key has a binding")
	}
}

// TestHelpEntriesRankTableOrder checks that a generated help row keeps the
// table's wording and gives earlier bindings the higher priority, so a
// narrow bar keeps the first keys.
func TestHelpEntriesRankTableOrder(t *testing.T) {
	entries := ContextHelpEntries(KeyContextPicker)
	if len(entries) < 2 || entries[0] != (HelpEntry{Keys: "enter", Label: "choose", Priority: len(entries)}) {
		t.Fatalf("picker entries = %+v, want enter: choose first", entries)
	}
	for index := 1; index < len(entries); index++ {
		if entries[index].Priority >= entries[index-1].Priority {
			t.Fatalf("entry %d (%q) does not rank below %q", index, entries[index].Keys, entries[index-1].Keys)
		}
	}
}

// TestCompactFooterNamesQuitOnce keeps the duplicate quit hint out: q is in
// the footer, ctrl+c only in the expanded help.
func TestCompactFooterNamesQuitOnce(t *testing.T) {
	quits := 0
	for _, entry := range CompactFooter {
		if entry.Label == "quit" {
			quits++
		}
		if entry.Keys == "ctrl+c" {
			t.Fatal("compact footer names ctrl+c; q is its one quit key")
		}
	}
	if quits != 1 {
		t.Fatalf("compact footer has %d quit entries, want 1", quits)
	}
	found := false
	for _, entry := range HelpGroupEntries(KeyGroupSession) {
		found = found || entry.Keys == "ctrl+c"
	}
	if !found {
		t.Fatal("ctrl+c left the expanded help")
	}
}

func TestKeycapPadsTheKeyOnTheRaisedFill(t *testing.T) {
	tokens := theme.For(theme.DefaultPalette())
	want := Run{Text: " ctrl+p ", Foreground: tokens.AccentText, Background: tokens.SurfaceHi, Bold: true}
	if got := Keycap("ctrl+p", tokens); got != want {
		t.Fatalf("Keycap = %#v, want %#v", got, want)
	}
}
