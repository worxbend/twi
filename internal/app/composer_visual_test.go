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

func TestComposerIsARoundedInputCard(t *testing.T) {
	h := newMockHarness(t, "alpha", config.Default(), nil)
	h.resize(88, 20)
	focusComposerByKey(h)
	h.setComposer("hello chat")
	layout := harnessLayout(h)

	view := ansi.Strip(harnessComposer(h))
	if got, want := lineCount(view), 3; got != want {
		t.Fatalf("composer height = %d, want %d:\n%s", got, want, view)
	}
	assertLinesExactWidth(t, view, layout.width)
	rows := strings.Split(view, "\n")
	for index, want := range []string{"╭─", "┃ hello chat█", "╰─ #alpha · ready ─"} {
		if !strings.HasPrefix(rows[index], want) {
			t.Fatalf("composer row %d = %q, want it to start %q", index, rows[index], want)
		}
	}
	if !strings.HasSuffix(rows[0], "╮") || !strings.HasSuffix(rows[1], "│") || !strings.HasSuffix(rows[2], "╯") {
		t.Fatalf("composer card is not closed on the right:\n%s", view)
	}
	if strings.ContainsAny(view, "✉⌨") || strings.Contains(view, "Chat ·") {
		t.Fatalf("composer still draws the old mail footer:\n%s", view)
	}
}

// TestComposerFocusCueIsAGlyph checks that focus changes the card by more
// than color: the left edge turns heavy as the frame lights up.
func TestComposerFocusCueIsAGlyph(t *testing.T) {
	h := newMockHarness(t, "alpha", config.Default(), nil)
	h.resize(72, 18)

	idle := harnessComposer(h)
	if plain := ansi.Strip(idle); strings.Contains(plain, "┃") || !strings.HasPrefix(strings.Split(plain, "\n")[1], "│") {
		t.Fatalf("idle composer = %q, want a light │ edge and no ┃", plain)
	}
	focusComposerByKey(h)
	focused := harnessComposer(h)
	if plain := ansi.Strip(focused); !strings.HasPrefix(strings.Split(plain, "\n")[1], "┃") {
		t.Fatalf("focused composer = %q, want a heavy ┃ edge", plain)
	}
	idleTop, focusedTop := strings.Split(idle, "\n")[0], strings.Split(focused, "\n")[0]
	if ansi.Strip(idleTop) != ansi.Strip(focusedTop) || idleTop == focusedTop {
		t.Fatal("focus should light the frame without changing its top border's text")
	}
}

func TestComposerFocusSwapsPlaceholderForBlockCursor(t *testing.T) {
	h := newMockHarness(t, "alpha", config.Default(), nil)
	h.resize(72, 18)

	unfocused := ansi.Strip(harnessComposer(h))
	if !strings.Contains(unfocused, "Message #alpha…") || strings.Contains(unfocused, "█") {
		t.Fatalf("unfocused composer should show placeholder without cursor:\n%s", unfocused)
	}

	focusComposerByKey(h)
	focused := ansi.Strip(harnessComposer(h))
	if strings.Contains(focused, "Message #alpha…") || !strings.Contains(focused, "█") {
		t.Fatalf("focused empty composer should show only the block cursor:\n%s", focused)
	}
}

func TestComposerCursorBlinksFromSharedFrameClock(t *testing.T) {
	h := newMockHarness(t, "alpha", config.Default(), nil)
	h.resize(72, 18)
	focusComposerByKey(h)

	h.m.frames.lastFrameAt = time.UnixMilli(1000)
	visible := ansi.Strip(harnessComposer(h))
	h.m.frames.lastFrameAt = time.UnixMilli(1500)
	hidden := ansi.Strip(harnessComposer(h))
	if !strings.Contains(visible, "█") || strings.Contains(hidden, "█") {
		t.Fatalf("cursor blink states incorrect:\nvisible:\n%s\nhidden:\n%s", visible, hidden)
	}
	if lipgloss.Width(strings.Split(visible, "\n")[0]) != lipgloss.Width(strings.Split(hidden, "\n")[0]) {
		t.Fatal("cursor blink changed composer line width")
	}
}

func TestComposerKeepsLongUnicodeDraftTailBesideCursor(t *testing.T) {
	h := newMockHarness(t, "alpha", config.Default(), nil)
	h.resize(32, 18)
	focusComposerByKey(h)
	h.setComposer(strings.Repeat("old-", 12) + "latest 😀")

	view := ansi.Strip(harnessComposer(h))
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
	h := newMockHarness(t, "alpha", config.Default(), nil)
	h.resize(88, 20)
	focusComposerByKey(h)
	h.setComposer("thanks!")
	h.setReply(&composerReplyContext{MessageID: "parent", Author: "viewer", Text: "question for chat"})
	h.sending().state = composerSendRateLimited

	view := ansi.Strip(harnessComposer(h))
	for _, want := range []string{"↩ Replying to @viewer · question for chat", " esc ", "thanks!", "rate limited"} {
		if !strings.Contains(view, want) {
			t.Fatalf("reply composer missing %q:\n%s", want, view)
		}
	}
	if got, want := lineCount(view), 4; got != want {
		t.Fatalf("reply composer height = %d, want %d:\n%s", got, want, view)
	}
	if rows := strings.Split(view, "\n"); !strings.Contains(rows[1], "Replying to") || !strings.Contains(rows[2], "thanks!") {
		t.Fatalf("reply chip is not the row above the draft:\n%s", view)
	}
}

func TestComposerCompactsWithoutOverflow(t *testing.T) {
	for _, width := range []int{24, 8, 7, 5, 4, 1} {
		h := newMockHarness(t, "alpha", config.Default(), nil)
		h.resize(width, 8)
		focusComposerByKey(h)
		h.setComposer("hello 😀 表")
		layout := harnessLayout(h)
		view := ansi.Strip(harnessComposer(h))

		if got := lineCount(view); got != layout.composerHeight {
			t.Fatalf("width %d composer height = %d, want %d:\n%s", width, got, layout.composerHeight, view)
		}
		assertViewFits(t, view, width, 0)
	}
}

func TestComposerUsesReadableFallbackAtBoundaryWidths(t *testing.T) {
	for _, width := range []int{5, 6, 7} {
		h := newMockHarness(t, "alpha", config.Default(), nil)
		h.resize(width, 8)
		focusComposerByKey(h)
		h.setComposer("hello")
		layout := harnessLayout(h)
		if layout.composerFramed {
			t.Fatalf("width %d composerFramed = true, want readable plain fallback", width)
		}
		if view := ansi.Strip(harnessComposer(h)); !strings.Contains(view, "ello") || !strings.Contains(view, "█") {
			t.Fatalf("width %d fallback hid the draft:\n%s", width, view)
		}
	}

	h := newMockHarness(t, "alpha", config.Default(), nil)
	h.resize(8, 8)
	focusComposerByKey(h)
	h.setComposer("hello")
	if layout := harnessLayout(h); !layout.composerFramed || !strings.Contains(harnessComposer(h), "█") {
		t.Fatalf("width 8 should use the compact surface with a cursor:\n%s", harnessComposer(h))
	}
}

func TestPlainComposerKeepsLongDraftTailVisible(t *testing.T) {
	for _, width := range []int{5, 6, 7} {
		h := newMockHarness(t, "alpha", config.Default(), nil)
		h.resize(width, 8)
		focusComposerByKey(h)
		h.setComposer("old-old-newest")
		view := ansi.Strip(harnessComposer(h))
		if !strings.Contains(view, "est█") || strings.Contains(view, "old-") {
			t.Fatalf("width %d plain fallback did not keep the draft tail visible:\n%s", width, view)
		}
	}
}

func TestCompactComposerKeepsReplyContextVisible(t *testing.T) {
	h := newMockHarness(t, "alpha", config.Default(), nil)
	h.resize(48, 8)
	focusComposerByKey(h)
	h.setComposer("reply draft")
	h.setReply(&composerReplyContext{MessageID: "parent", Author: "viewer", Text: "original message"})
	layout := harnessLayout(h)
	if layout.composerHeight != composerCompactHeight {
		t.Fatalf("compact composer height = %d, want %d", layout.composerHeight, composerCompactHeight)
	}

	view := ansi.Strip(harnessComposer(h))
	rows := strings.Split(view, "\n")
	if !strings.Contains(rows[0], "reply draft") || !strings.HasPrefix(rows[1], "╰─  ↩ Replying to @viewer") {
		t.Fatalf("compact reply composer = draft then the reply chip in the bottom border, got:\n%s", view)
	}
	if !strings.HasSuffix(rows[1], " esc  ╯") || !strings.Contains(rows[1], "…") {
		t.Fatalf("compact reply chip should be cut with … and keep its esc keycap:\n%s", view)
	}
}

// TestComposerIsCompactOnShortTerminals pins the compact card at 16 rows
// and below: one draft row over the bottom border, so a 48x10 terminal
// still shows three rows of chat.
func TestComposerIsCompactOnShortTerminals(t *testing.T) {
	for height := 6; height <= 24; height++ {
		h := newMockHarness(t, "alpha", config.Default(), nil)
		h.resize(48, height)
		h.setReply(&composerReplyContext{MessageID: "parent", Author: "viewer", Text: "original"})
		want := composerCardHeight + 1
		if height <= composerCompactMaxHeight {
			want = composerCompactHeight
		}
		if got := harnessLayout(h).composerHeight; got != want {
			t.Fatalf("height %d composer = %d rows, want %d", height, got, want)
		}
	}
	h := newScreenshotHarness(t, "claude", "grouped", 48, 10)
	layout := harnessLayout(h)
	if layout.chat.contentHeight < 3 {
		t.Fatalf("48x10 chat shows %d rows, want at least 3", layout.chat.contentHeight)
	}
	view := ansi.Strip(harnessComposer(h))
	if rows := strings.Split(view, "\n"); len(rows) != 2 || strings.TrimSpace(strings.Trim(rows[0], "│")) == "" {
		t.Fatalf("compact composer should be a draft row and the bottom border with no blank row:\n%s", view)
	}
}

// TestComposerFooterColorsTheSendState pins the bottom border's chips: the
// channel, then the send state in its own color.
func TestComposerFooterColorsTheSendState(t *testing.T) {
	h := newMockHarness(t, "alpha", config.Default(), nil)
	tok := tokens(h.m)
	for state, want := range map[composerSendState]string{
		"": tok.SuccessText, composerSendQueued: tok.WarningText, composerSendSending: tok.WarningText,
		composerSendSucceeded: tok.SuccessText, composerSendFailed: tok.ErrorText, composerSendRateLimited: tok.ErrorText,
	} {
		h.sending().state = state
		runs := composerMetadataSegments(h.m)
		if runs[0].Text != "#alpha" || runs[len(runs)-1].Foreground != want {
			t.Fatalf("state %v footer = %+v, want #alpha and the state in %s", state, runs, want)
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
			h.setComposer(tt.draft)

			h.press(tea.KeyPressMsg{Code: tea.KeyBackspace})

			if got := h.composer(); got != tt.want {
				t.Fatalf("composer after backspace = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestComposerBackspaceOutsideComposerKeepsTheDraft(t *testing.T) {
	h := newMockHarness(t, "alpha", config.Default(), nil)
	h.setComposer("draft")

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

// keycapOne is "1" with emoji presentation and the combining keycap: two
// cells wide by termtext and lipgloss alike, now both measure with x/ansi.
const keycapOne = "1\uFE0F\u20E3"

func TestComposerKeepsCursorAfterKeycapAtTheEdge(t *testing.T) {
	h := newMockHarness(t, "alpha", config.Default(), nil)
	h.resize(40, 18)
	h.press(tea.KeyPressMsg{Code: tea.KeyTab})
	h.setComposer(strings.Repeat("x", 80) + keycapOne)

	layout := harnessLayout(h)
	view := ansi.Strip(harnessComposer(h))
	if !strings.Contains(view, keycapOne+"█") {
		t.Fatalf("composer dropped the cursor after a keycap draft tail:\n%s", view)
	}
	assertLinesExactWidth(t, view, layout.width)
}
