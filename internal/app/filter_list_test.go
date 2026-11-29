package app

import (
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestFilterListMoveWrapsAroundBothEnds(t *testing.T) {
	list := filterList{selected: 2}
	list.move(1, 3)
	if list.selected != 0 {
		t.Fatalf("move(1) off the end = %d, want 0", list.selected)
	}
	list.move(-1, 3)
	if list.selected != 2 {
		t.Fatalf("move(-1) off the start = %d, want 2 (the last row)", list.selected)
	}
	list.move(-1, 3)
	if list.selected != 1 {
		t.Fatalf("move(-1) = %d, want 1", list.selected)
	}
}

func TestFilterListMoveWithNoRowsParksAtZero(t *testing.T) {
	list := filterList{selected: 7}
	list.move(1, 0)
	if list.selected != 0 {
		t.Fatalf("move on an empty list = %d, want 0", list.selected)
	}
}

func TestFilterListClampDoesNotWrap(t *testing.T) {
	// Past the end lands on the last row rather than jumping back to the
	// first, which is what separates clamp from move.
	list := filterList{selected: 9}
	list.clamp(3)
	if list.selected != 2 {
		t.Fatalf("clamp(3) with selected=9 = %d, want 2", list.selected)
	}

	list = filterList{selected: -4}
	list.clamp(3)
	if list.selected != 0 {
		t.Fatalf("clamp(3) with selected=-4 = %d, want 0", list.selected)
	}

	list = filterList{selected: 1}
	list.clamp(0)
	if list.selected != 0 {
		t.Fatalf("clamp on an empty list = %d, want 0", list.selected)
	}

	list = filterList{selected: 1}
	list.clamp(5)
	if list.selected != 1 {
		t.Fatalf("clamp left an in-range selection at %d, want 1", list.selected)
	}
}

func TestFilterListEditsResetTheHighlight(t *testing.T) {
	list := filterList{query: "ka", selected: 4}
	list.insert([]rune("pp"))
	if list.query != "kapp" || list.selected != 0 {
		t.Fatalf("insert = %q/%d, want \"kapp\"/0", list.query, list.selected)
	}

	list.selected = 3
	list.deleteGrapheme()
	if list.query != "kap" || list.selected != 0 {
		t.Fatalf("deleteGrapheme = %q/%d, want \"kap\"/0", list.query, list.selected)
	}

	list.selected = 2
	list.clearQuery()
	if list.query != "" || list.selected != 0 {
		t.Fatalf("clearQuery = %q/%d, want \"\"/0", list.query, list.selected)
	}
}

func TestFilterListDeleteGraphemeOnEmptyQueryKeepsTheHighlight(t *testing.T) {
	// Nothing was edited, so there is no reason to move the highlight.
	list := filterList{selected: 3}
	list.deleteGrapheme()
	if list.query != "" || list.selected != 3 {
		t.Fatalf("deleteGrapheme on an empty query = %q/%d, want \"\"/3", list.query, list.selected)
	}
}

// TestFilterListDeleteGraphemeRemovesOneCluster checks that backspace in
// every searchable overlay removes one grapheme cluster. It used to remove
// one rune, which left a skin-tone base, one regional indicator, a broken ZWJ
// sequence or a bare letter without its accent behind (FEAT-012).
func TestFilterListDeleteGraphemeRemovesOneCluster(t *testing.T) {
	tests := []struct {
		name, query, want string
	}{
		{name: "empty", query: "", want: ""},
		{name: "ascii", query: "kappa", want: "kapp"},
		{name: "trailing 2-byte rune", query: "café", want: "caf"},
		{name: "CJK", query: "日本語", want: "日本"},
		{name: "4-byte rune", query: "pog🎉", want: "pog"},
		{name: "combining accent goes with its letter (FEAT-012)", query: "caf" + eCombining, want: "caf"},
		{name: "ZWJ family goes whole (FEAT-012)", query: "pog" + familyZWJ, want: "pog"},
		{name: "skin tone goes with its base (FEAT-012)", query: "pog" + thumbsUpMedium, want: "pog"},
		{name: "flag goes whole (FEAT-012)", query: "pog" + flagUkraine, want: "pog"},
		{name: "trailing space", query: "two words ", want: "two words"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			list := filterList{query: tt.query}
			list.deleteGrapheme()
			if list.query != tt.want {
				t.Fatalf("deleteGrapheme(%q) = %q, want %q", tt.query, list.query, tt.want)
			}
		})
	}
}

func TestFilterListInsertDropsControlCharacters(t *testing.T) {
	list := filterList{query: "pog"}
	list.insert([]rune("\x1b[31m\x07ok"))
	if list.query != "pog[31mok" {
		t.Fatalf("insert = %q, want control characters dropped", list.query)
	}
}

func TestHandleFilterListKeyCoversTheSharedKeys(t *testing.T) {
	tests := []struct {
		name         string
		msg          tea.KeyPressMsg
		start        filterList
		count        int
		wantQuery    string
		wantSelected int
	}{
		{
			name:         "up wraps to the last row",
			msg:          tea.KeyPressMsg{Code: tea.KeyUp},
			start:        filterList{selected: 0},
			count:        4,
			wantSelected: 3,
		},
		{
			name:         "down advances",
			msg:          tea.KeyPressMsg{Code: tea.KeyDown},
			start:        filterList{selected: 0},
			count:        4,
			wantSelected: 1,
		},
		{
			name:         "tab advances like down",
			msg:          tea.KeyPressMsg{Code: tea.KeyTab},
			start:        filterList{selected: 0},
			count:        4,
			wantSelected: 1,
		},
		{
			name:      "runes are appended",
			msg:       tea.KeyPressMsg{Text: string([]rune("ok"))},
			start:     filterList{query: "so", selected: 2},
			count:     4,
			wantQuery: "sook",
		},
		{
			name:      "space is typed, not swallowed",
			msg:       tea.KeyPressMsg{Code: tea.KeySpace},
			start:     filterList{query: "two", selected: 2},
			count:     4,
			wantQuery: "two ",
		},
		{
			name:      "backspace trims a rune",
			msg:       tea.KeyPressMsg{Code: tea.KeyBackspace},
			start:     filterList{query: "pog🎉", selected: 2},
			count:     4,
			wantQuery: "pog",
		},
		{
			name:      "ctrl+h is backspace on terminals that send it",
			msg:       tea.KeyPressMsg{Code: 'h', Mod: tea.ModCtrl},
			start:     filterList{query: "pog", selected: 2},
			count:     4,
			wantQuery: "po",
		},
		{
			name:      "ctrl+u clears the query",
			msg:       tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl},
			start:     filterList{query: "pog", selected: 2},
			count:     4,
			wantQuery: "",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			list := test.start
			if !handleFilterListKey(test.msg, &list, test.count).handled {
				t.Fatalf("handleFilterListKey(%v) reported the key as unhandled", test.msg.Code)
			}
			if list.query != test.wantQuery {
				t.Fatalf("query = %q, want %q", list.query, test.wantQuery)
			}
			if list.selected != test.wantSelected {
				t.Fatalf("selected = %d, want %d", list.selected, test.wantSelected)
			}
		})
	}
}

func TestHandleFilterListKeyLeavesOtherKeysAlone(t *testing.T) {
	// Escape and enter mean something different in every overlay, so the
	// shared helper must report them as unhandled and touch nothing.
	for _, keyType := range []rune{tea.KeyEsc, tea.KeyEnter, tea.KeyLeft, tea.KeyHome} {
		list := filterList{query: "pog", selected: 2}
		if handleFilterListKey(tea.KeyPressMsg{Code: keyType}, &list, 4).handled {
			t.Fatalf("handleFilterListKey(%v) reported the key as handled, want unhandled", keyType)
		}
		if list.query != "pog" || list.selected != 2 {
			t.Fatalf("unhandled key changed the list to %q/%d", list.query, list.selected)
		}
	}
}

func TestHandleFilterListKeyReportsQueryChanges(t *testing.T) {
	tests := []struct {
		name  string
		msg   tea.KeyPressMsg
		query string
		want  bool
	}{
		{name: "typed text", msg: tea.KeyPressMsg{Text: "a"}, query: "po", want: true},
		{name: "space", msg: tea.KeyPressMsg{Code: tea.KeySpace}, query: "po", want: true},
		{name: "backspace", msg: tea.KeyPressMsg{Code: tea.KeyBackspace}, query: "po", want: true},
		{name: "ctrl+u", msg: tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl}, query: "po", want: true},
		{name: "backspace on an empty query", msg: tea.KeyPressMsg{Code: tea.KeyBackspace}},
		{name: "ctrl+u on an empty query", msg: tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl}},
		{name: "text the line editor drops", msg: tea.KeyPressMsg{Text: "\x07"}, query: "po"},
		{name: "moving the highlight", msg: tea.KeyPressMsg{Code: tea.KeyDown}, query: "po"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			list := filterList{query: test.query, selected: 1}
			if got := handleFilterListKey(test.msg, &list, 4).queryChanged; got != test.want {
				t.Fatalf("queryChanged = %v, want %v (query now %q)", got, test.want, list.query)
			}
		})
	}
}
