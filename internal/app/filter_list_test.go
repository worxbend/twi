package app

import (
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/app/widget"
)

func TestStepSelectionWrapsAroundBothEnds(t *testing.T) {
	if next, _ := widget.StepSelection("down", 2, 3, 1); next != 0 {
		t.Fatalf("down off the end = %d, want 0", next)
	}
	if next, _ := widget.StepSelection("up", 0, 3, 1); next != 2 {
		t.Fatalf("up off the start = %d, want 2 (the last row)", next)
	}
	if next, _ := widget.StepSelection("up", 2, 3, 1); next != 1 {
		t.Fatalf("up = %d, want 1", next)
	}
}

func TestStepSelectionWithNoRowsParksAtZero(t *testing.T) {
	if next, ok := widget.StepSelection("down", 7, 0, 1); next != 0 || !ok {
		t.Fatalf("down on an empty list = %d/%v, want 0/true", next, ok)
	}
}

func TestStepSelectionLeavesOtherKeysAlone(t *testing.T) {
	if next, ok := widget.StepSelection("left", 2, 3, 1); next != 2 || ok {
		t.Fatalf("left = %d/%v, want 2/false", next, ok)
	}
}

func TestFilterListClampDoesNotWrap(t *testing.T) {
	// Past the end lands on the last row rather than jumping back to the
	// first, which is what separates clamp from move.
	list := widget.FilterList{Selected: 9}
	list.Clamp(3)
	if list.Selected != 2 {
		t.Fatalf("clamp(3) with selected=9 = %d, want 2", list.Selected)
	}

	list = widget.FilterList{Selected: -4}
	list.Clamp(3)
	if list.Selected != 0 {
		t.Fatalf("clamp(3) with selected=-4 = %d, want 0", list.Selected)
	}

	list = widget.FilterList{Selected: 1}
	list.Clamp(0)
	if list.Selected != 0 {
		t.Fatalf("clamp on an empty list = %d, want 0", list.Selected)
	}

	list = widget.FilterList{Selected: 1}
	list.Clamp(5)
	if list.Selected != 1 {
		t.Fatalf("clamp left an in-range selection at %d, want 1", list.Selected)
	}
}

// TestFilterListApplyIsTheOneSelectionRule covers FEAT-004: a query edit
// sends the highlight to the top row, and the row count clamps it. The edits
// themselves used to reset the highlight, and only some overlays clamped.
func TestFilterListApplyIsTheOneSelectionRule(t *testing.T) {
	list := widget.FilterList{Query: "kapp", Selected: 4}
	list.Apply(widget.FilterListEffect{Handled: true, QueryChanged: true}, 10)
	if list.Selected != 0 {
		t.Fatalf("apply after a query edit = %d, want 0", list.Selected)
	}

	list.Selected = 7
	list.Apply(widget.FilterListEffect{Handled: true}, 3)
	if list.Selected != 2 {
		t.Fatalf("apply with 3 rows and selected=7 = %d, want 2 (clamped)", list.Selected)
	}

	list.Selected = 1
	list.Apply(widget.FilterListEffect{Handled: true}, 3)
	if list.Selected != 1 {
		t.Fatalf("apply moved an in-range highlight to %d, want 1", list.Selected)
	}
}

func TestFilterListPasteFollowsTheSelectionRule(t *testing.T) {
	list := widget.FilterList{Query: "ka", Selected: 4}
	eff := list.Paste("pp", func() int { return 6 })
	if !eff.QueryChanged || list.Query != "kapp" || list.Selected != 0 {
		t.Fatalf("paste = %+v, %q/%d, want a query change to \"kapp\"/0", eff, list.Query, list.Selected)
	}

	list.Selected = 9
	eff = list.Paste("\x07", func() int { return 6 })
	if eff.QueryChanged || list.Query != "kapp" || list.Selected != 5 {
		t.Fatalf("paste of dropped text = %+v, %q/%d, want no query change, \"kapp\"/5", eff, list.Query, list.Selected)
	}
}

func TestFilterListDeleteGraphemeOnEmptyQueryKeepsTheHighlight(t *testing.T) {
	// Nothing was edited, so there is no reason to move the highlight.
	list := widget.FilterList{Selected: 3}
	list.DeleteGrapheme()
	if list.Query != "" || list.Selected != 3 {
		t.Fatalf("deleteGrapheme on an empty query = %q/%d, want \"\"/3", list.Query, list.Selected)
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
			list := widget.FilterList{Query: tt.query}
			list.DeleteGrapheme()
			if list.Query != tt.want {
				t.Fatalf("deleteGrapheme(%q) = %q, want %q", tt.query, list.Query, tt.want)
			}
		})
	}
}

func TestFilterListInsertDropsControlCharacters(t *testing.T) {
	list := widget.FilterList{Query: "pog"}
	list.Insert([]rune("\x1b[31m\x07ok"))
	if list.Query != "pog[31mok" {
		t.Fatalf("insert = %q, want control characters dropped", list.Query)
	}
}

type filterListSharedKeyCase struct {
	name         string
	msg          tea.KeyPressMsg
	start        widget.FilterList
	count        int
	wantQuery    string
	wantSelected int
}

var filterListSharedKeyCases = []filterListSharedKeyCase{
	{
		name:         "up wraps to the last row",
		msg:          tea.KeyPressMsg{Code: tea.KeyUp},
		start:        widget.FilterList{Selected: 0},
		count:        4,
		wantSelected: 3,
	},
	{
		name:         "down advances",
		msg:          tea.KeyPressMsg{Code: tea.KeyDown},
		start:        widget.FilterList{Selected: 0},
		count:        4,
		wantSelected: 1,
	},
	{
		name:         "tab advances like down",
		msg:          tea.KeyPressMsg{Code: tea.KeyTab},
		start:        widget.FilterList{Selected: 0},
		count:        4,
		wantSelected: 1,
	},
	{
		name:      "runes are appended",
		msg:       tea.KeyPressMsg{Text: string([]rune("ok"))},
		start:     widget.FilterList{Query: "so", Selected: 2},
		count:     4,
		wantQuery: "sook",
	},
	{
		name:      "space is typed, not swallowed",
		msg:       tea.KeyPressMsg{Code: tea.KeySpace},
		start:     widget.FilterList{Query: "two", Selected: 2},
		count:     4,
		wantQuery: "two ",
	},
	{
		name:      "backspace trims a rune",
		msg:       tea.KeyPressMsg{Code: tea.KeyBackspace},
		start:     widget.FilterList{Query: "pog🎉", Selected: 2},
		count:     4,
		wantQuery: "pog",
	},
	{
		name:      "ctrl+h is backspace on terminals that send it",
		msg:       tea.KeyPressMsg{Code: 'h', Mod: tea.ModCtrl},
		start:     widget.FilterList{Query: "pog", Selected: 2},
		count:     4,
		wantQuery: "po",
	},
	{
		name:      "ctrl+u clears the query",
		msg:       tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl},
		start:     widget.FilterList{Query: "pog", Selected: 2},
		count:     4,
		wantQuery: "",
	},
}

func TestHandleFilterListKeyCoversTheSharedKeys(t *testing.T) {
	for _, test := range filterListSharedKeyCases {
		t.Run(test.name, func(t *testing.T) {
			list := test.start
			if !widget.HandleFilterListKey(test.msg, &list, func() int { return test.count }, 2).Handled {
				t.Fatalf("handleFilterListKey(%v) reported the key as unhandled", test.msg.Code)
			}
			if list.Query != test.wantQuery {
				t.Fatalf("query = %q, want %q", list.Query, test.wantQuery)
			}
			if list.Selected != test.wantSelected {
				t.Fatalf("selected = %d, want %d", list.Selected, test.wantSelected)
			}
		})
	}
}

func TestHandleFilterListKeyLeavesOtherKeysAlone(t *testing.T) {
	// Escape and enter mean something different in every overlay, so the
	// shared helper must report them as unhandled and touch nothing. Home
	// used to be in this list; FEAT-024 made it a shared list key.
	for _, keyType := range []rune{tea.KeyEsc, tea.KeyEnter, tea.KeyLeft} {
		list := widget.FilterList{Query: "pog", Selected: 2}
		if widget.HandleFilterListKey(tea.KeyPressMsg{Code: keyType}, &list, func() int { return 4 }, 2).Handled {
			t.Fatalf("handleFilterListKey(%v) reported the key as handled, want unhandled", keyType)
		}
		if list.Query != "pog" || list.Selected != 2 {
			t.Fatalf("unhandled key changed the list to %q/%d", list.Query, list.Selected)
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
			list := widget.FilterList{Query: test.query, Selected: 1}
			if got := widget.HandleFilterListKey(test.msg, &list, func() int { return 4 }, 2).QueryChanged; got != test.want {
				t.Fatalf("queryChanged = %v, want %v (query now %q)", got, test.want, list.Query)
			}
		})
	}
}

// TestHandleFilterListKeyNavigatesLikeEveryList covers FEAT-024: every list
// shares shift+tab, home/end and pgup/pgdown. Before, no list had shift+tab,
// only the theme page had home/end, and no picker had page keys.
func TestHandleFilterListKeyNavigatesLikeEveryList(t *testing.T) {
	tests := []struct {
		name         string
		msg          tea.KeyPressMsg
		selected     int
		count        int
		wantSelected int
	}{
		{name: "shift+tab steps back", msg: tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift}, selected: 2, count: 6, wantSelected: 1},
		{name: "shift+tab wraps to the last row", msg: tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift}, count: 6, wantSelected: 5},
		{name: "home jumps to the first row", msg: tea.KeyPressMsg{Code: tea.KeyHome}, selected: 4, count: 6},
		{name: "end jumps to the last row", msg: tea.KeyPressMsg{Code: tea.KeyEnd}, selected: 1, count: 6, wantSelected: 5},
		{name: "pgdown steps a page", msg: tea.KeyPressMsg{Code: tea.KeyPgDown}, selected: 1, count: 6, wantSelected: 3},
		{name: "pgdown stops at the last row", msg: tea.KeyPressMsg{Code: tea.KeyPgDown}, selected: 4, count: 6, wantSelected: 5},
		{name: "pgup steps a page", msg: tea.KeyPressMsg{Code: tea.KeyPgUp}, selected: 4, count: 6, wantSelected: 2},
		{name: "pgup stops at the first row", msg: tea.KeyPressMsg{Code: tea.KeyPgUp}, selected: 1, count: 6},
		{name: "end on an empty list parks at 0", msg: tea.KeyPressMsg{Code: tea.KeyEnd}, selected: 3},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			list := widget.FilterList{Query: "po", Selected: test.selected}
			eff := widget.HandleFilterListKey(test.msg, &list, func() int { return test.count }, 2)
			if !eff.Handled || eff.QueryChanged {
				t.Fatalf("effect = %+v, want handled without a query change", eff)
			}
			if list.Selected != test.wantSelected || list.Query != "po" {
				t.Fatalf("list = %q/%d, want \"po\"/%d", list.Query, list.Selected, test.wantSelected)
			}
		})
	}
}
