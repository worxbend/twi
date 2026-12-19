package widget

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

const (
	testSkinTone  = "\U0001F44D\U0001F3FD"
	testFlag      = "\U0001F1FA\U0001F1E6"
	testFamilyZWJ = "\U0001F468\u200D\U0001F469\u200D\U0001F467\u200D\U0001F466"
	testCombining = "e\u0301"
	testKeycap    = "1\uFE0F\u20E3"
	testIndic     = "\u0915\u094D\u0937\u093F"
)

func TestLineEditorMovesByGraphemeCluster(t *testing.T) {
	clusters := []string{"a", testSkinTone, testFlag, testFamilyZWJ, testCombining, "日", "本", testKeycap, testIndic, "z"}
	text := strings.Join(clusters, "")
	ed := LineEditor{Text: text}

	// Step left one grapheme cluster at a time from end to start.
	wantOffsets := make([]int, len(clusters)+1)
	for i, c := range clusters {
		wantOffsets[i+1] = wantOffsets[i] + len(c)
	}
	if ed.Cursor() != wantOffsets[len(clusters)] {
		t.Fatalf("initial cursor = %d, want %d", ed.Cursor(), wantOffsets[len(clusters)])
	}
	for i := range slices.Backward(clusters) {
		ed.HandleKey(tea.KeyPressMsg{Code: tea.KeyLeft})
		if ed.Cursor() != wantOffsets[i] {
			t.Fatalf("after left to cluster %d: cursor = %d, want %d", i, ed.Cursor(), wantOffsets[i])
		}
	}
	ed.HandleKey(tea.KeyPressMsg{Code: tea.KeyLeft})
	if ed.Cursor() != 0 {
		t.Fatalf("left past start moved cursor to %d, want 0", ed.Cursor())
	}

	// Step right back to end, one grapheme cluster at a time.
	for i := 1; i <= len(clusters); i++ {
		ed.HandleKey(tea.KeyPressMsg{Code: tea.KeyRight})
		if ed.Cursor() != wantOffsets[i] {
			t.Fatalf("after right to cluster %d: cursor = %d, want %d", i, ed.Cursor(), wantOffsets[i])
		}
	}
	ed.HandleKey(tea.KeyPressMsg{Code: tea.KeyRight})
	if ed.Cursor() != len(text) {
		t.Fatalf("right past end moved cursor to %d, want %d", ed.Cursor(), len(text))
	}
}

func TestLineEditorMiddleInsertAndDeletePreserveClusters(t *testing.T) {
	ed := LineEditor{Text: "hi " + testFamilyZWJ + " 日本"}
	ed.HandleKey(tea.KeyPressMsg{Code: tea.KeyLeft}) // before 本
	ed.HandleKey(tea.KeyPressMsg{Code: tea.KeyLeft}) // before 日
	ed.HandleKey(tea.KeyPressMsg{Code: tea.KeyLeft}) // before space after ZWJ
	ed.Insert("!")
	if got, want := ed.String(), "hi "+testFamilyZWJ+"! 日本"; got != want {
		t.Fatalf("after middle insert = %q, want %q", got, want)
	}
	// Delete-forward removes space, then 日.
	ed.HandleKey(tea.KeyPressMsg{Code: tea.KeyDelete})
	ed.HandleKey(tea.KeyPressMsg{Code: tea.KeyDelete})
	if got, want := ed.String(), "hi "+testFamilyZWJ+"!本"; got != want {
		t.Fatalf("after delete-forward = %q, want %q", got, want)
	}
	// Backspace removes !, then the entire ZWJ family.
	ed.HandleKey(tea.KeyPressMsg{Code: tea.KeyBackspace})
	ed.HandleKey(tea.KeyPressMsg{Code: tea.KeyBackspace})
	if got, want := ed.String(), "hi 本"; got != want {
		t.Fatalf("after middle backspace = %q, want %q", got, want)
	}
}

func TestLineEditorMiddleInsertRespectsMaxRunes(t *testing.T) {
	ed := LineEditor{Text: "abcd", MaxRunes: 5}
	ed.SetCursor(2) // "ab|cd"
	if capped := ed.Insert("XYZ"); !capped {
		t.Fatal("middle insert past MaxRunes reported capped = false")
	}
	if got, want := ed.String(), "abXcd"; got != want {
		t.Fatalf("text = %q, want %q", got, want)
	}
	if ed.BeforeCursor() != "abX" || ed.AfterCursor() != "cd" {
		t.Fatalf("split = %q | %q, want abX | cd", ed.BeforeCursor(), ed.AfterCursor())
	}

	// Inserting a 2-rune flag when only 1 rune remains must not split it or eat after.
	ed = LineEditor{Text: "abcd", MaxRunes: 5}
	ed.SetCursor(2)
	if capped := ed.Insert(testFlag); !capped || ed.String() != "abcd" {
		t.Fatalf("flag cap = capped:%v text:%q, want true / abcd", capped, ed.String())
	}
}

func TestLineEditorHomeEndAndNoCtrlECollision(t *testing.T) {
	ed := LineEditor{Text: "hello world"}
	ed.HandleKey(tea.KeyPressMsg{Code: tea.KeyHome})
	if ed.Cursor() != 0 {
		t.Fatalf("home cursor = %d, want 0", ed.Cursor())
	}
	ed.HandleKey(tea.KeyPressMsg{Code: tea.KeyEnd})
	if ed.Cursor() != len(ed.Text) {
		t.Fatalf("end cursor = %d, want %d", ed.Cursor(), len(ed.Text))
	}
	ed.HandleKey(tea.KeyPressMsg{Code: 'a', Mod: tea.ModCtrl})
	if ed.Cursor() != 0 {
		t.Fatalf("ctrl+a cursor = %d, want 0", ed.Cursor())
	}
	// ctrl+e must stay unhandled so the shell's emote picker binding never collides.
	if handled, _ := ed.ApplyKey(tea.KeyPressMsg{Code: 'e', Mod: tea.ModCtrl}); handled {
		t.Fatal("ctrl+e was handled by LineEditor, collides with emote picker")
	}
	ed.HandleKey(tea.KeyPressMsg{Code: 'e', Mod: tea.ModAlt})
	if ed.Cursor() != len(ed.Text) {
		t.Fatalf("alt+e cursor = %d, want %d", ed.Cursor(), len(ed.Text))
	}
}

func TestLineEditorWordMovementAndWordDelete(t *testing.T) {
	ed := LineEditor{Text: "hey " + testFamilyZWJ + "  日本語 chat"}
	for _, key := range []tea.KeyPressMsg{
		{Code: 'b', Mod: tea.ModAlt},
		{Code: tea.KeyLeft, Mod: tea.ModCtrl},
		{Code: tea.KeyLeft, Mod: tea.ModAlt},
	} {
		ed.HandleKey(key)
	}
	if got, want := ed.BeforeCursor(), "hey "; got != want {
		t.Fatalf("before cursor after 3 word-lefts = %q, want %q", got, want)
	}
	ed.HandleKey(tea.KeyPressMsg{Code: 'f', Mod: tea.ModAlt})
	if got, want := ed.BeforeCursor(), "hey "+testFamilyZWJ; got != want {
		t.Fatalf("before cursor after alt+f = %q, want %q", got, want)
	}
	ed.HandleKey(tea.KeyPressMsg{Code: tea.KeyRight, Mod: tea.ModCtrl})
	if got, want := ed.BeforeCursor(), "hey "+testFamilyZWJ+"  日本語"; got != want {
		t.Fatalf("before cursor after ctrl+right = %q, want %q", got, want)
	}

	// ctrl+w removes "日本語", leaving "hey <family>  " before " chat".
	ed.HandleKey(tea.KeyPressMsg{Code: 'w', Mod: tea.ModCtrl})
	if got, want := ed.String(), "hey "+testFamilyZWJ+"   chat"; got != want {
		t.Fatalf("after ctrl+w = %q, want %q", got, want)
	}
	// alt+backspace skips spaces and removes the whole ZWJ family.
	ed.HandleKey(tea.KeyPressMsg{Code: tea.KeyBackspace, Mod: tea.ModAlt})
	if got, want := ed.String(), "hey  chat"; got != want {
		t.Fatalf("after alt+backspace = %q, want %q", got, want)
	}
}

func TestInputHistoryRecordsStashesAndBounds(t *testing.T) {
	var h InputHistory
	if _, ok := h.Previous("draft"); ok {
		t.Fatal("empty history returned Previous ok=true")
	}
	h.Record("first")
	h.Record("first") // consecutive duplicate skipped
	h.Record("second")

	got, ok := h.Previous("wip")
	if !ok || got != "second" {
		t.Fatalf("first Previous = %q, %v; want second, true", got, ok)
	}
	got, ok = h.Previous("second")
	if !ok || got != "first" {
		t.Fatalf("second Previous = %q, %v; want first, true", got, ok)
	}
	if _, ok := h.Previous("first"); ok {
		t.Fatal("Previous past oldest returned ok=true")
	}
	got, ok = h.Next()
	if !ok || got != "second" {
		t.Fatalf("first Next = %q, %v; want second, true", got, ok)
	}
	got, ok = h.Next()
	if !ok || got != "wip" {
		t.Fatalf("Next past newest = %q, %v; want stashed wip, true", got, ok)
	}
	if _, ok := h.Next(); ok {
		t.Fatal("Next outside browse returned ok=true")
	}

	for i := range maxInputHistory + 10 {
		h.Record(fmt.Sprintf("msg-%d", i))
	}
	if len(h.entries) != maxInputHistory {
		t.Fatalf("history len = %d, want capped at %d", len(h.entries), maxInputHistory)
	}
}
