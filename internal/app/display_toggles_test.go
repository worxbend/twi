package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/worxbend/twi/internal/app/widget"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/display"
	"github.com/worxbend/twi/internal/twitch"
)

// displayTestHarness returns a harness with a deterministic three-message
// conversation: two consecutive messages from one author (so grouping has
// something to collapse) followed by a different author.
func displayTestHarness(t *testing.T) *shellHarness {
	t.Helper()
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	cfg.Path = filepath.Join(t.TempDir(), "config.toml")

	h := newMockHarness(t, "alpha", cfg, nil)
	h.resize(88, 20)
	now := time.Date(2026, 8, 1, 20, 0, 0, 0, time.Local)
	messages := []twitch.ChatMessage{
		{
			ID: "1", Channel: "alpha", AuthorLogin: "alice_l", DisplayName: "Alice_L",
			Timestamp: now, Type: twitch.MessageTypeChat, Text: "hey everyone",
			Badges: []twitch.Badge{{SetID: "moderator", ID: "1"}},
		},
		{
			ID: "2", Channel: "alpha", AuthorLogin: "alice_l", DisplayName: "Alice_L",
			Timestamp: now, Type: twitch.MessageTypeChat, Text: "still me talking",
		},
		{
			ID: "3", Channel: "alpha", AuthorLogin: "bobby", DisplayName: "Bobby",
			Timestamp: now, Type: twitch.MessageTypeChat, Text: "hi there",
		},
	}
	state := h.channel("alpha")
	state.timeline.seedSettled(messages)
	state.timeline.dropReveals()
	for _, message := range messages {
		state.roster.ObserveMessage(message)
	}
	return h
}

func TestGroupedLayoutNamesAuthorOncePerRun(t *testing.T) {
	h := displayTestHarness(t)
	h.m.display.messageLayout = display.LayoutGrouped

	text := harnessChatText(h)
	// Two consecutive Alice messages share one header; Bobby starts a new one.
	if got := strings.Count(text, "Alice_L"); got != 1 {
		t.Fatalf("grouped chat names Alice_L %d times, want 1:\n%s", got, text)
	}
	if !strings.Contains(text, "Bobby") {
		t.Fatalf("grouped chat missing the second author:\n%s", text)
	}
	for _, want := range []string{"hey everyone", "still me talking", "hi there"} {
		if !strings.Contains(text, want) {
			t.Fatalf("grouped chat missing message %q:\n%s", want, text)
		}
	}
}

// TestInlineLayoutNamesAuthorOncePerRun pins the inline group rhythm: an
// author's run names them once, with their badge, on its first message. A
// continuation draws its clock in the first message's clock column and its
// text right after it, with no badge or name.
func TestInlineLayoutNamesAuthorOncePerRun(t *testing.T) {
	h := displayTestHarness(t)
	h.m.display.messageLayout = display.LayoutInline

	text := harnessChatText(h)
	for author, want := range map[string]int{"Alice_L": 1, "Bobby": 1, "⚔": 1} {
		if got := strings.Count(text, author); got != want {
			t.Fatalf("inline chat draws %q %d times, want %d:\n%s", author, got, want, text)
		}
	}
	rows := strings.Split(text, "\n")
	first := ansi.Strip(chatRowContaining(t, rows, "hey everyone"))
	continued := ansi.Strip(chatRowContaining(t, rows, "still me talking"))
	clock := strings.Index(first, "20:00")
	if clock < 0 || strings.Index(continued, "20:00") != clock {
		t.Fatalf("continuation clock is not in the first message's column:\n%s\n%s", first, continued)
	}
	if got, want := strings.Index(continued, "still"), clock+len("20:00 "); got != want {
		t.Fatalf("continuation text starts at column %d, want %d after the clock:\n%s", got, want, continued)
	}
}

func TestCycleMessageLayoutRotatesAndPersists(t *testing.T) {
	h := displayTestHarness(t)
	path := filepath.Join(t.TempDir(), "config.toml")
	h.m.settings.saving = widget.NewPreferenceSaving(config.Config{Path: path}.PreferencesFile())
	if h.m.display.messageLayout != display.LayoutInline {
		t.Fatalf("default layout = %q, want inline", h.m.display.messageLayout)
	}

	for _, want := range []display.LayoutMode{display.LayoutGrouped, display.LayoutCompact, display.LayoutInline} {
		h.m = pressAndSave(t, h.m, tea.KeyPressMsg{Code: 'g', Mod: tea.ModCtrl})
		if h.m.display.messageLayout != want {
			t.Fatalf("layout after ctrl+g = %q, want %q", h.m.display.messageLayout, want)
		}
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile(%q) error = %v", path, err)
	}
	if !strings.Contains(string(data), `message_layout = "inline"`) {
		t.Fatalf("config did not persist the layout choice:\n%s", data)
	}
}

func TestCycleBadgeModeRotatesAndChangesRendering(t *testing.T) {
	h := displayTestHarness(t)

	// glyph (default) -> text -> off -> glyph
	if got := harnessChatText(h); !strings.Contains(got, "⚔") {
		t.Fatalf("default badge rendering missing glyph:\n%s", got)
	}

	h.press(tea.KeyPressMsg{Code: 'b', Mod: tea.ModCtrl})
	if h.m.display.badgeMode != display.BadgeModeText {
		t.Fatalf("badge mode after one ctrl+b = %q, want text", h.m.display.badgeMode)
	}
	if got := harnessChatText(h); !strings.Contains(got, "[mod") || strings.Contains(got, "⚔") {
		t.Fatalf("text badge mode rendering wrong:\n%s", got)
	}

	h.press(tea.KeyPressMsg{Code: 'b', Mod: tea.ModCtrl})
	if h.m.display.badgeMode != display.BadgeModeOff {
		t.Fatalf("badge mode after two ctrl+b = %q, want off", h.m.display.badgeMode)
	}
	if got := harnessChatText(h); strings.Contains(got, "[mod") || strings.Contains(got, "⚔") {
		t.Fatalf("badges still rendered when off:\n%s", got)
	}

	h.press(tea.KeyPressMsg{Code: 'b', Mod: tea.ModCtrl})
	if h.m.display.badgeMode != display.BadgeModeGlyph {
		t.Fatalf("badge mode after three ctrl+b = %q, want glyph again", h.m.display.badgeMode)
	}
}

func TestToggleFullUsernameShowsLogin(t *testing.T) {
	h := displayTestHarness(t)
	h.messages()[0].DisplayName = "アリス"
	h.messages()[0].AuthorLogin = "alice_l"

	if got := harnessChatText(h); strings.Contains(got, "(alice_l)") {
		t.Fatalf("login shown before enabling full usernames:\n%s", got)
	}

	h.press(tea.KeyPressMsg{Code: 'n', Mod: tea.ModCtrl})
	if !h.m.display.fullUsername {
		t.Fatal("ctrl+n did not enable full usernames")
	}
	if got := harnessChatText(h); !strings.Contains(got, "アリス (alice_l)") {
		t.Fatalf("full username not rendered:\n%s", got)
	}
}

func TestToggleEmoteHighlightFlipsRenderOption(t *testing.T) {
	h := displayTestHarness(t)
	if !h.m.display.highlightEmotes {
		t.Fatal("emote highlighting should default on")
	}

	h.press(tea.KeyPressMsg{Code: 'y', Mod: tea.ModCtrl})
	if h.m.display.highlightEmotes {
		t.Fatal("ctrl+y did not disable emote highlighting")
	}
	if renderOptions(h.m, 60).HighlightEmotes {
		t.Fatal("render options still request emote highlighting after the toggle")
	}
}

func TestDisplayToggleSaveErrorIsReportedAsync(t *testing.T) {
	// Nest the config under a regular file so the write genuinely fails:
	// a merely missing directory is created on demand. An unwritable path
	// must not roll back the change the user just made.
	blocker := filepath.Join(t.TempDir(), "not-a-directory")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatalf("WriteFile(%q) error = %v", blocker, err)
	}
	h := newPreferencesHarness(t, config.Config{Path: filepath.Join(blocker, "config.toml")}.PreferencesFile())

	cmd := h.send(tea.KeyPressMsg{Code: 'g', Mod: tea.ModCtrl})
	if cmd == nil {
		t.Fatal("ctrl+g returned no command, want the preferences save")
	}
	if notice := h.notice(); strings.Contains(notice, "not saved") {
		t.Fatalf("notice = %q before the save ran, want no outcome yet", notice)
	}
	h.run(cmd)
	if h.m.display.messageLayout != display.LayoutGrouped {
		t.Fatalf("layout = %q after a failed save, want the change applied anyway", h.m.display.messageLayout)
	}
	if notice := h.notice(); !strings.Contains(notice, "not saved") {
		t.Fatalf("notice = %q, want it to report the failed save", notice)
	}
}

func TestMessageGroupSurfaceAndRailFollowAuthorColor(t *testing.T) {
	h := displayTestHarness(t)

	alice := chatRowBlock{message: &h.messages()[0]}
	bobby := chatRowBlock{message: &h.messages()[2]}
	phase := gradientPhase(h.m, railGradientSteps)

	// Two different authors at the same stripe parity must still be
	// distinguishable, which is the whole point of tinting by identity.
	if paintBlock(h.m, alice, 0, phase).background == paintBlock(h.m, bobby, 0, phase).background {
		t.Fatal("different authors share a group background at the same stripe parity")
	}
	if paintBlock(h.m, alice, 0, phase).rail == paintBlock(h.m, bobby, 0, phase).rail {
		t.Fatal("different authors share a rail color")
	}
	// The same author is stable across frames and stripe parity changes hue
	// only slightly, so a user's block stays recognizable.
	if paintBlock(h.m, alice, 0, phase).rail != paintBlock(h.m, alice, 1, phase).rail {
		t.Fatal("one author's rail color changed with stripe parity")
	}
}

func TestNoticeRowsKeepNeutralAccentTreatment(t *testing.T) {
	h := displayTestHarness(t)
	notice := chatRowBlock{message: &twitch.ChatMessage{
		ID: "n1", Channel: "alpha", Type: twitch.MessageTypeNotice, Text: "system notice",
	}}

	// A notice has no real author, so it must not be tinted by a fabricated
	// identity color: it sits on the neutral raised surface.
	if got, want := paintBlock(h.m, notice, 0, gradientPhase(h.m, railGradientSteps)).background, tokens(h.m).SurfaceHi; got != want {
		t.Fatalf("notice background = %q, want the untinted raised surface %q", got, want)
	}
}

// Reveal frames are rendered when a message arrives, before the grouping
// pass that runs at draw time. Grouped layout must therefore predict
// continuation correctly, or an animating message repeats the author header
// that the message above it already shows.
func TestGroupedLayoutDoesNotRepeatHeaderWhileAnimating(t *testing.T) {
	cfg := config.Default()
	cfg.UI.AnimationMode = "fast"
	cfg.UI.MessageLayout = "grouped"
	cfg.Path = filepath.Join(t.TempDir(), "config.toml")

	h := newMockHarness(t, "alpha", cfg, nil)
	h.resize(88, 20)
	now := time.Date(2026, 8, 1, 20, 0, 0, 0, time.Local)
	state := h.channel("alpha")
	state.timeline.seedSettled([]twitch.ChatMessage{{
		ID: "1", Channel: "alpha", AuthorLogin: "alice", DisplayName: "Alice",
		Timestamp: now, Type: twitch.MessageTypeChat, Text: "first message",
	}})
	state.timeline.dropReveals()

	// Same author: the arriving message must not re-announce "Alice".
	h.send(chatArrived(twitch.ChatMessage{
		ID: "2", Channel: "alpha", AuthorLogin: "alice", DisplayName: "Alice",
		Timestamp: now, Type: twitch.MessageTypeChat, Text: "animated continuation",
	}))
	if len(state.timeline.activeOrder) == 0 {
		t.Fatal("test setup failed: expected an in-flight reveal")
	}
	if got := strings.Count(harnessChatText(h), "Alice"); got != 1 {
		t.Fatalf("animating same-author message repeated the header %d times:\n%s", got, harnessChatText(h))
	}

	// A different author does start a new group, header and all.
	h.send(chatArrived(twitch.ChatMessage{
		ID: "3", Channel: "alpha", AuthorLogin: "bob", DisplayName: "Bob",
		Timestamp: now, Type: twitch.MessageTypeChat, Text: "new author",
	}))
	if got := strings.Count(harnessChatText(h), "Alice"); got != 1 {
		t.Fatalf("Alice header count changed after a different author arrived:\n%s", harnessChatText(h))
	}
}
