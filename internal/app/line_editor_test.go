package app

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/app/widget"
)

const (
	thumbsUpMedium = "\U0001F44D\U0001F3FD"                       // base + skin-tone modifier
	flagUkraine    = "\U0001F1FA\U0001F1E6"                       // two regional indicators
	familyZWJ      = "\U0001F468\u200D\U0001F469\u200D\U0001F467" // three people joined by ZWJ
	eCombining     = "e\u0301"                                    // e + combining acute
)

func TestDeleteLastGrapheme(t *testing.T) {
	tests := []struct {
		name, text, want string
	}{
		{name: "empty stays empty", text: "", want: ""},
		{name: "ascii", text: "ab", want: "a"},
		{name: "single ascii", text: "a", want: ""},
		{name: "skin tone", text: "a" + thumbsUpMedium, want: "a"},
		{name: "flag", text: "x" + flagUkraine, want: "x"},
		{name: "ZWJ family", text: familyZWJ, want: ""},
		{name: "combining mark", text: eCombining, want: ""},
		{name: "combining mark after text", text: "caf" + eCombining, want: "caf"},
		{name: "CJK", text: "日本", want: "日"},
		{name: "two flags lose one", text: flagUkraine + flagUkraine, want: flagUkraine},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := widget.DeleteLastGrapheme(tt.text); got != tt.want {
				t.Fatalf("deleteLastGrapheme(%q) = %q, want %q", tt.text, got, tt.want)
			}
		})
	}
}

func TestSanitizeTypedText(t *testing.T) {
	tests := []struct {
		name, text, want string
	}{
		{name: "plain text is kept", text: "gg wp", want: "gg wp"},
		{name: "line breaks become spaces", text: "a\r\nb", want: "a  b"},
		{name: "tab becomes a space", text: "a\tb", want: "a b"},
		{name: "C0 controls are dropped", text: "a\x07\x1b[31mb", want: "a[31mb"},
		{name: "DEL is dropped", text: "a\x7fb", want: "ab"},
		{name: "C1 controls are dropped", text: "a\u009b31mb\u0085", want: "a31mb"},
		{name: "emoji and combining marks are kept", text: familyZWJ + eCombining, want: familyZWJ + eCombining},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := widget.SanitizeTypedText(tt.text); got != tt.want {
				t.Fatalf("sanitizeTypedText(%q) = %q, want %q", tt.text, got, tt.want)
			}
		})
	}
}

func TestLineEditorInsert(t *testing.T) {
	tests := []struct {
		name       string
		editor     widget.LineEditor
		insert     string
		want       string
		wantCapped bool
	}{
		{name: "appends to the end", editor: widget.LineEditor{Text: "gg"}, insert: " wp", want: "gg wp"},
		{name: "sanitizes what it inserts", editor: widget.LineEditor{}, insert: "a\nb\x1b", want: "a b"},
		{name: "no cap when maxRunes is zero", editor: widget.LineEditor{}, insert: strings.Repeat("x", 600), want: strings.Repeat("x", 600)},
		{name: "space at the cap is refused", editor: widget.LineEditor{Text: strings.Repeat("x", 5), MaxRunes: 5}, insert: " ", want: strings.Repeat("x", 5), wantCapped: true},
		{name: "cap counts runes, not cells", editor: widget.LineEditor{MaxRunes: 3}, insert: "日本語中", want: "日本語", wantCapped: true},
		{name: "cap never splits a skin tone", editor: widget.LineEditor{Text: "abcd", MaxRunes: 5}, insert: thumbsUpMedium, want: "abcd", wantCapped: true},
		{name: "cap never splits a flag", editor: widget.LineEditor{Text: "abc", MaxRunes: 4}, insert: flagUkraine, want: "abc", wantCapped: true},
		{name: "cap never splits a ZWJ family", editor: widget.LineEditor{MaxRunes: 4}, insert: familyZWJ, want: "", wantCapped: true},
		{name: "whole cluster that fits is kept", editor: widget.LineEditor{Text: "abc", MaxRunes: 5}, insert: flagUkraine, want: "abc" + flagUkraine},
		{name: "combining mark at the cap keeps the text already there", editor: widget.LineEditor{Text: "abce", MaxRunes: 4}, insert: "\u0301", want: "abce", wantCapped: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			editor := tt.editor
			capped := editor.Insert(tt.insert)
			if got := editor.String(); got != tt.want {
				t.Fatalf("text = %q, want %q", got, tt.want)
			}
			if capped != tt.wantCapped {
				t.Fatalf("capped = %v, want %v", capped, tt.wantCapped)
			}
		})
	}
}

func TestLineEditorBackspaceRemovesOneGrapheme(t *testing.T) {
	editor := widget.LineEditor{Text: "hi" + familyZWJ}

	editor.Backspace()

	if got := editor.String(); got != "hi" {
		t.Fatalf("text after backspace = %q, want %q", got, "hi")
	}
}

func TestLineEditorHandleKey(t *testing.T) {
	tests := []struct {
		name   string
		editor widget.LineEditor
		key    tea.KeyPressMsg
		want   string
	}{
		{name: "text is inserted", editor: widget.LineEditor{Text: "g"}, key: tea.KeyPressMsg{Text: "g"}, want: "gg"},
		{name: "space is inserted", editor: widget.LineEditor{Text: "g"}, key: tea.KeyPressMsg{Code: tea.KeySpace}, want: "g "},
		{name: "space respects the cap", editor: widget.LineEditor{Text: "gg", MaxRunes: 2}, key: tea.KeyPressMsg{Code: tea.KeySpace}, want: "gg"},
		{name: "backspace removes a flag", editor: widget.LineEditor{Text: "g" + flagUkraine}, key: tea.KeyPressMsg{Code: tea.KeyBackspace}, want: "g"},
		{name: "ctrl+h is backspace", editor: widget.LineEditor{Text: "g" + thumbsUpMedium}, key: tea.KeyPressMsg{Code: 'h', Mod: tea.ModCtrl}, want: "g"},
		{name: "ctrl+u clears", editor: widget.LineEditor{Text: "gg"}, key: tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl}, want: ""},
		{name: "keys without text are ignored", editor: widget.LineEditor{Text: "gg"}, key: tea.KeyPressMsg{Code: tea.KeyLeft}, want: "gg"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			editor := tt.editor
			editor.HandleKey(tt.key)
			if got := editor.String(); got != tt.want {
				t.Fatalf("text = %q, want %q", got, tt.want)
			}
		})
	}
}
