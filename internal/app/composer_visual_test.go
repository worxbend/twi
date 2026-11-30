package app

import (
	"github.com/charmbracelet/x/ansi"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/termtext"
)

func TestComposerUsesOpenCodeInspiredSurfaceAnatomy(t *testing.T) {
	model := newMockModel("alpha", config.Default())
	model.width, model.height = 88, 20
	model.focus = focusComposer
	activeChannelState(model).composer.text = "hello chat"
	layout := model.layout()

	view := ansi.Strip(composerView(model, layout))
	if got, want := lineCount(view), 4; got != want {
		t.Fatalf("composer height = %d, want %d:\n%s", got, want, view)
	}
	assertLinesExactWidth(t, view, layout.width)
	for _, want := range []string{"▌", "hello chat", "█", "Chat", "#alpha", "ready"} {
		if !strings.Contains(view, want) {
			t.Fatalf("composer missing %q:\n%s", want, view)
		}
	}
	for _, boxBorder := range []string{"┌", "┐", "└", "┘", "─"} {
		if strings.Contains(view, boxBorder) {
			t.Fatalf("composer retained full box border %q:\n%s", boxBorder, view)
		}
	}
}

func TestComposerFocusCueIsAGlyph(t *testing.T) {
	model := newMockModel("alpha", config.Default())
	model.width, model.height = 72, 18
	layout := model.layout()

	unfocused := ansi.Strip(composerView(model, layout))
	if strings.Contains(unfocused, "▌") || !strings.Contains(unfocused, "│") {
		t.Fatalf("unfocused composer rail = %q, want │ and not ▌", unfocused)
	}
	model.focus = focusComposer
	focused := ansi.Strip(composerView(model, layout))
	if !strings.Contains(focused, "▌") || strings.Contains(focused, "│") {
		t.Fatalf("focused composer rail = %q, want ▌ and not │", focused)
	}
}

func TestComposerFocusSwapsPlaceholderForBlockCursor(t *testing.T) {
	model := newMockModel("alpha", config.Default())
	model.width, model.height = 72, 18
	layout := model.layout()

	unfocused := ansi.Strip(composerView(model, layout))
	if !strings.Contains(unfocused, "Message #alpha…") || strings.Contains(unfocused, "█") {
		t.Fatalf("unfocused composer should show placeholder without cursor:\n%s", unfocused)
	}

	model.focus = focusComposer
	focused := ansi.Strip(composerView(model, layout))
	if strings.Contains(focused, "Message #alpha…") || !strings.Contains(focused, "█") {
		t.Fatalf("focused empty composer should show only the block cursor:\n%s", focused)
	}
}

func TestComposerCursorBlinksFromSharedFrameClock(t *testing.T) {
	model := newMockModel("alpha", config.Default())
	model.width, model.height = 72, 18
	model.focus = focusComposer
	layout := model.layout()

	model.frames.lastFrameAt = time.UnixMilli(1000)
	visible := ansi.Strip(composerView(model, layout))
	model.frames.lastFrameAt = time.UnixMilli(1500)
	hidden := ansi.Strip(composerView(model, layout))
	if !strings.Contains(visible, "█") || strings.Contains(hidden, "█") {
		t.Fatalf("cursor blink states incorrect:\nvisible:\n%s\nhidden:\n%s", visible, hidden)
	}
	if lipgloss.Width(strings.Split(visible, "\n")[0]) != lipgloss.Width(strings.Split(hidden, "\n")[0]) {
		t.Fatal("cursor blink changed composer line width")
	}
}

func TestComposerKeepsLongUnicodeDraftTailBesideCursor(t *testing.T) {
	model := newMockModel("alpha", config.Default())
	model.width, model.height = 32, 18
	model.focus = focusComposer
	activeChannelState(model).composer.text = strings.Repeat("old-", 12) + "latest 😀"

	view := ansi.Strip(composerView(model, model.layout()))
	if !strings.Contains(view, "latest 😀█") {
		t.Fatalf("composer did not keep the draft tail beside its cursor:\n%s", view)
	}
}

func TestTakeTailPreservesWideGrapheme(t *testing.T) {
	const family = "👨‍👩‍👧‍👦"
	if got := termtext.TakeTail("0123456789tail", 4); got != "tail" {
		t.Fatalf("ASCII tail = %q, want tail", got)
	}
	if got := termtext.TakeTail("prefix "+family, 2); got != family {
		t.Fatalf("ZWJ tail = %q, want %q", got, family)
	}
}

func TestComposerShowsReplyAndSendStateInSurface(t *testing.T) {
	model := newMockModel("alpha", config.Default())
	model.width, model.height = 88, 20
	model.focus = focusComposer
	state := activeChannelState(model)
	state.composer.text = "thanks!"
	state.composer.replyTo = &composerReplyContext{MessageID: "parent", Author: "viewer", Text: "question for chat"}
	state.sending.state = composerSendRateLimited

	view := ansi.Strip(composerView(model, model.layout()))
	for _, want := range []string{"Replying to viewer", "question for chat", "thanks!", "rate limited"} {
		if !strings.Contains(view, want) {
			t.Fatalf("reply composer missing %q:\n%s", want, view)
		}
	}
	if got, want := lineCount(view), 5; got != want {
		t.Fatalf("reply composer height = %d, want %d:\n%s", got, want, view)
	}
}

func TestComposerCompactsWithoutOverflow(t *testing.T) {
	for _, width := range []int{24, 8, 7, 5, 4, 1} {
		model := newMockModel("alpha", config.Default())
		model.width, model.height = width, 8
		model.focus = focusComposer
		activeChannelState(model).composer.text = "hello 😀 表"
		layout := model.layout()
		view := ansi.Strip(composerView(model, layout))

		if got := lineCount(view); got != layout.composerHeight {
			t.Fatalf("width %d composer height = %d, want %d:\n%s", width, got, layout.composerHeight, view)
		}
		assertViewFits(t, view, width, 0)
	}
}

func TestComposerUsesReadableFallbackAtBoundaryWidths(t *testing.T) {
	for _, width := range []int{5, 6, 7} {
		model := newMockModel("alpha", config.Default())
		model.width, model.height = width, 8
		model.focus = focusComposer
		activeChannelState(model).composer.text = "hello"
		layout := model.layout()
		if layout.composerFramed {
			t.Fatalf("width %d composerFramed = true, want readable plain fallback", width)
		}
		if view := ansi.Strip(composerView(model, layout)); !strings.Contains(view, "ello") || !strings.Contains(view, "█") {
			t.Fatalf("width %d fallback hid the draft:\n%s", width, view)
		}
	}

	model := newMockModel("alpha", config.Default())
	model.width, model.height = 8, 8
	model.focus = focusComposer
	activeChannelState(model).composer.text = "hello"
	if layout := model.layout(); !layout.composerFramed || !strings.Contains(composerView(model, layout), "█") {
		t.Fatalf("width 8 should use the compact surface with a cursor:\n%s", composerView(model, layout))
	}
}

func TestPlainComposerKeepsLongDraftTailVisible(t *testing.T) {
	for _, width := range []int{5, 6, 7} {
		model := newMockModel("alpha", config.Default())
		model.width, model.height = width, 8
		model.focus = focusComposer
		activeChannelState(model).composer.text = "old-old-newest"
		view := ansi.Strip(composerView(model, model.layout()))
		if !strings.Contains(view, "est█") || strings.Contains(view, "old-") {
			t.Fatalf("width %d plain fallback did not keep the draft tail visible:\n%s", width, view)
		}
	}
}

func TestCompactComposerKeepsReplyContextVisible(t *testing.T) {
	model := newMockModel("alpha", config.Default())
	model.width, model.height = 48, 8
	model.focus = focusComposer
	state := activeChannelState(model)
	state.composer.text = "reply draft"
	state.composer.replyTo = &composerReplyContext{MessageID: "parent", Author: "viewer", Text: "original message"}
	layout := model.layout()
	if layout.composerHeight != 3 {
		t.Fatalf("compact composer height = %d, want 3", layout.composerHeight)
	}

	view := ansi.Strip(composerView(model, layout))
	for _, want := range []string{"Replying to viewer", "reply draft", "Chat", "#alpha"} {
		if !strings.Contains(view, want) {
			t.Fatalf("compact reply composer missing %q:\n%s", want, view)
		}
	}
}

// TestComposerBackspaceRemovesTheLastGrapheme checks that backspace removes
// one grapheme cluster, not one rune: a combining mark or skin-tone modifier
// goes together with its base (SHELL-019).
func TestComposerBackspaceRemovesTheLastGrapheme(t *testing.T) {
	tests := []struct {
		name, draft, want string
	}{
		{name: "empty draft stays empty", draft: "", want: ""},
		{name: "ascii", draft: "abc", want: "ab"},
		{name: "wide rune", draft: "日本", want: "日"},
		{name: "combining mark goes with its base (SHELL-019)", draft: "caf" + eCombining, want: "caf"},
		{name: "skin-tone modifier goes with its base (SHELL-019)", draft: "a" + thumbsUpMedium, want: "a"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newMockHarness(t, "alpha", config.Default(), nil)
			h.press(tea.KeyPressMsg{Code: tea.KeyTab})
			h.channel("alpha").composer.text = tt.draft

			h.press(tea.KeyPressMsg{Code: tea.KeyBackspace})

			if got := h.composer(); got != tt.want {
				t.Fatalf("composer after backspace = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestComposerBackspaceOutsideComposerKeepsTheDraft(t *testing.T) {
	h := newMockHarness(t, "alpha", config.Default(), nil)
	h.channel("alpha").composer.text = "draft"

	h.press(tea.KeyPressMsg{Code: tea.KeyBackspace})

	if got := h.composer(); got != "draft" {
		t.Fatalf("composer after chat-focus backspace = %q, want draft kept", got)
	}
}

func TestReplyContextLineNamesAuthorAndRedactsText(t *testing.T) {
	tests := []struct {
		name  string
		reply *composerReplyContext
		width int
		want  string
	}{
		{name: "no reply", reply: nil, width: 40, want: ""},
		{name: "author and text", reply: &composerReplyContext{Author: "alice", Text: "hi there"}, width: 40, want: " Replying to alice: hi there" + strings.Repeat(" ", 12)},
		{name: "author only", reply: &composerReplyContext{Author: "alice"}, width: 40, want: " Replying to alice" + strings.Repeat(" ", 22)},
		{name: "token redacted", reply: &composerReplyContext{Author: "alice", Text: "oauth:abcdefghijklmnopqrstuvwxyz0123"}, width: 60, want: " Replying to alice: [redacted]" + strings.Repeat(" ", 30)},
		{name: "truncated to width", reply: &composerReplyContext{Author: "alice", Text: "a long reply that will not fit"}, width: 20, want: " Replying to alice: "},
		{name: "zero width clamps to one cell", reply: &composerReplyContext{Author: "alice"}, width: 0, want: " "},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newMockHarness(t, "alpha", config.Default(), nil)
			h.channel("alpha").composer.replyTo = tt.reply

			if got := replyContextLine(h.m, tt.width); got != tt.want {
				t.Fatalf("replyContextLine(%d) = %q, want %q", tt.width, got, tt.want)
			}
		})
	}
}

// keycapOne is "1" with emoji presentation and the combining keycap: termtext
// measures it one cell wide, lipgloss two.
const keycapOne = "1\uFE0F\u20E3"

func TestComposerKeepsCursorAfterKeycapAtTheEdge(t *testing.T) {
	h := newMockHarness(t, "alpha", config.Default(), nil)
	h.resize(40, 18)
	h.press(tea.KeyPressMsg{Code: tea.KeyTab})
	h.channel("alpha").composer.text = strings.Repeat("x", 80) + keycapOne

	layout := h.m.layout()
	view := ansi.Strip(composerView(h.m, layout))
	if !strings.Contains(view, keycapOne+"█") {
		t.Fatalf("composer dropped the cursor after a keycap draft tail:\n%s", view)
	}
	assertLinesExactWidth(t, view, layout.width)
}
