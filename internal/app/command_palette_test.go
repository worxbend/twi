package app

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/livechat"
	"github.com/worxbend/twi/internal/livechat/livechattest"
)

// openPaletteModel builds a shell with the command palette open and the
// typewriter reveal switched off, so these tests see the palette's own state
// rather than an animation frame.
func openPaletteModel(t *testing.T) shellModel {
	t.Helper()
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	model := newMockModel("alpha", cfg)
	model.width, model.height = 96, 24
	model.overlays.active = overlayPalette
	return model
}

func TestCommandPaletteKeyWrapsSelectionAroundTheResultList(t *testing.T) {
	model := openPaletteModel(t)
	last := len(model.visibleCommandPaletteCommands()) - 1
	if last < 1 {
		t.Fatalf("palette shows %d commands, want at least 2 for a wrap test", last+1)
	}

	model, _ = model.handleCommandPaletteKey(tea.KeyPressMsg{Code: tea.KeyUp})
	if model.overlays.palette.selected != last {
		t.Fatalf("up from the first row = %d, want %d (the last row)", model.overlays.palette.selected, last)
	}
	model, _ = model.handleCommandPaletteKey(tea.KeyPressMsg{Code: tea.KeyDown})
	if model.overlays.palette.selected != 0 {
		t.Fatalf("down from the last row = %d, want 0", model.overlays.palette.selected)
	}
	model, _ = model.handleCommandPaletteKey(tea.KeyPressMsg{Code: tea.KeyTab})
	if model.overlays.palette.selected != 1 {
		t.Fatalf("tab = %d, want 1 (tab moves like down)", model.overlays.palette.selected)
	}
}

// TestEveryPaletteCommandHasARun guards the command registry: run is the
// row's action, and a row without one would panic when chosen.
func TestEveryPaletteCommandHasARun(t *testing.T) {
	model := openPaletteModel(t)
	for _, command := range model.commandPaletteCommands() {
		if command.run == nil {
			t.Errorf("palette command %q has no run", command.title)
		}
	}
}

func TestCommandPaletteTypingFiltersAndReturnsToTheTopRow(t *testing.T) {
	model := openPaletteModel(t)
	model.overlays.palette.selected = 3

	for _, r := range "quit" {
		model, _ = model.handleCommandPaletteKey(tea.KeyPressMsg{Text: string([]rune{r})})
	}
	if model.overlays.palette.query != "quit" {
		t.Fatalf("query = %q, want %q", model.overlays.palette.query, "quit")
	}
	if model.overlays.palette.selected != 0 {
		t.Fatalf("selected after typing = %d, want 0", model.overlays.palette.selected)
	}
	commands := model.visibleCommandPaletteCommands()
	if len(commands) == 0 || commands[0].action != "quit" {
		t.Fatalf("filtered commands = %#v, want the quit command first", commands)
	}
}

func TestCommandPaletteSpaceTypesIntoTheQuery(t *testing.T) {
	model := openPaletteModel(t)
	for _, r := range "open" {
		model, _ = model.handleCommandPaletteKey(tea.KeyPressMsg{Text: string([]rune{r})})
	}
	model, _ = model.handleCommandPaletteKey(tea.KeyPressMsg{Code: tea.KeySpace})
	if model.overlays.palette.query != "open " {
		t.Fatalf("query after space = %q, want %q", model.overlays.palette.query, "open ")
	}
}

func TestCommandPaletteBackspaceRemovesAWholeRune(t *testing.T) {
	model := openPaletteModel(t)
	model.overlays.palette.query = "pog🎉"

	model, _ = model.handleCommandPaletteKey(tea.KeyPressMsg{Code: tea.KeyBackspace})
	if model.overlays.palette.query != "pog" {
		t.Fatalf("query after backspace = %q, want %q (the whole emoji removed)", model.overlays.palette.query, "pog")
	}
	model, _ = model.handleCommandPaletteKey(tea.KeyPressMsg{Code: 'h', Mod: tea.ModCtrl})
	if model.overlays.palette.query != "po" {
		t.Fatalf("query after ctrl+h = %q, want %q", model.overlays.palette.query, "po")
	}
	model, _ = model.handleCommandPaletteKey(tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl})
	if model.overlays.palette.query != "" {
		t.Fatalf("query after ctrl+u = %q, want empty", model.overlays.palette.query)
	}
}

// TestCommandPaletteClampsAnOutOfRangeSelection covers the palette's extra
// step over the other pickers: whatever key arrives, the highlight is pulled
// back inside the result list afterwards. A click in the palette pane can
// leave the highlight past the end of a list that has since been filtered
// down, and this is what rescues it.
func TestCommandPaletteClampsAnOutOfRangeSelection(t *testing.T) {
	model := openPaletteModel(t)
	model.overlays.palette.query = "quit"
	matches := len(model.visibleCommandPaletteCommands())
	if matches == 0 {
		t.Fatal("no commands match \"quit\", want at least one")
	}
	model.overlays.palette.selected = matches + 50

	// Left is not a palette key, so nothing but the clamp can move the
	// highlight here.
	model, _ = model.handleCommandPaletteKey(tea.KeyPressMsg{Code: tea.KeyLeft})
	if model.overlays.palette.selected != matches-1 {
		t.Fatalf("selected after clamp = %d, want %d (the last matching row)", model.overlays.palette.selected, matches-1)
	}
}

func TestCommandPaletteEscAndEnterStillEndTheOverlay(t *testing.T) {
	model := openPaletteModel(t)
	model.overlays.palette.query = "not a command that exists"
	updated, _ := model.handleCommandPaletteKey(tea.KeyPressMsg{Code: tea.KeyEsc})
	if updated.overlays.active == overlayPalette || updated.overlays.palette.query != "" {
		t.Fatalf("palette after esc = %#v, want closed and empty", updated.overlays.palette)
	}

	model = openPaletteModel(t)
	model.focus = focusChat
	for _, r := range "focus composer" {
		if r == ' ' {
			model, _ = model.handleCommandPaletteKey(tea.KeyPressMsg{Code: tea.KeySpace})
			continue
		}
		model, _ = model.handleCommandPaletteKey(tea.KeyPressMsg{Text: string([]rune{r})})
	}
	model, _ = model.handleCommandPaletteKey(tea.KeyPressMsg{Code: tea.KeyEnter})
	if model.overlays.active == overlayPalette {
		t.Fatal("palette.open after enter = true, want closed")
	}
	if model.focus != focusComposer {
		t.Fatalf("focus after running \"focus composer\" = %v, want the composer", model.focus)
	}
}

func TestCommandPaletteOpensFiltersExecutesAndCloses(t *testing.T) {
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	cfg.Chat.DefaultChannels = []string{"alpha", "beta", "gamma"}
	model := newMockModel("alpha", cfg)
	model.width = 88
	model.height = 15

	updated, cmd := model.Update(tea.KeyPressMsg{Code: 'p', Mod: tea.ModCtrl})
	model = updated.(shellModel)
	if cmd != nil {
		t.Fatalf("open palette returned command %#v, want nil", cmd)
	}
	if model.overlays.active != overlayPalette {
		t.Fatal("palette open = false, want true")
	}
	view := ansi.Strip(model.View().Content)
	for _, want := range []string{"Command", "Focus composer", "focus=palette"} {
		if !strings.Contains(view, want) {
			t.Fatalf("palette view missing %q:\n%s", want, view)
		}
	}
	if got, want := lineCount(view), 15; got != want {
		t.Fatalf("palette view line count = %d, want %d:\n%s", got, want, view)
	}

	updated, cmd = model.Update(tea.KeyPressMsg{Text: string([]rune("gamma"))})
	model = updated.(shellModel)
	if cmd != nil {
		t.Fatalf("palette filter returned command %#v, want nil", cmd)
	}
	if got, want := model.overlays.palette.query, "gamma"; got != want {
		t.Fatalf("palette query = %q, want %q", got, want)
	}
	commands := model.visibleCommandPaletteCommands()
	if len(commands) != 1 || commands[0].channel != "gamma" {
		t.Fatalf("filtered commands = %#v, want only switch to gamma", commands)
	}

	updated, cmd = model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	model = updated.(shellModel)
	if cmd != nil {
		t.Fatalf("palette channel switch returned command %#v, want nil without visible assets", cmd)
	}
	if model.overlays.active == overlayPalette {
		t.Fatal("palette open after execute = true, want false")
	}
	if got, want := model.activeChannelName(), "gamma"; got != want {
		t.Fatalf("active channel = %q, want %q", got, want)
	}
}

func TestCommandPaletteFilteringDoesNotMutateComposerReplyOrSelection(t *testing.T) {
	model := newMockModel("example", config.Default())
	model.activeChannelState().timeline.seedSettled(numberedMockMessages("example", 4))
	model.focus = focusComposer
	model.activeChannelState().composer.text = "draft text"
	model.activeChannelState().composer.replyTo = replyContextFromMessage(model.activeChannelState().timeline.messages[2])
	beforeReply := *model.activeChannelState().composer.replyTo

	updated, _ := model.Update(tea.KeyPressMsg{Code: 'p', Mod: tea.ModCtrl})
	model = updated.(shellModel)
	updated, cmd := model.Update(tea.KeyPressMsg{Text: string([]rune("help"))})
	model = updated.(shellModel)
	if cmd != nil {
		t.Fatalf("palette filter returned command %#v, want nil", cmd)
	}
	if got, want := model.activeChannelState().composer.text, "draft text"; got != want {
		t.Fatalf("composer text after palette filter = %q, want %q", got, want)
	}
	if got, want := model.overlays.palette.query, "help"; got != want {
		t.Fatalf("palette query = %q, want %q", got, want)
	}
	updated, cmd = model.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	model = updated.(shellModel)
	if cmd != nil {
		t.Fatalf("palette escape returned command %#v, want nil", cmd)
	}
	if model.overlays.active == overlayPalette {
		t.Fatal("palette open after esc = true, want false")
	}
	if got, want := model.focus, focusComposer; got != want {
		t.Fatalf("focus after palette esc = %v, want %v", got, want)
	}
	if got, want := model.activeChannelState().composer.text, "draft text"; got != want {
		t.Fatalf("composer text after palette esc = %q, want %q", got, want)
	}
	if model.activeChannelState().composer.replyTo == nil || *model.activeChannelState().composer.replyTo != beforeReply {
		t.Fatalf("replyTo after palette esc = %#v, want %#v", model.activeChannelState().composer.replyTo, beforeReply)
	}

	updated, _ = model.Update(tea.KeyPressMsg{Code: 'p', Mod: tea.ModCtrl})
	model = updated.(shellModel)
	updated, _ = model.Update(tea.KeyPressMsg{Text: string([]rune("focus chat"))})
	model = updated.(shellModel)
	updated, cmd = model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	model = updated.(shellModel)
	if cmd != nil {
		t.Fatalf("focus chat command returned command %#v, want nil", cmd)
	}
	if got, want := model.focus, focusChat; got != want {
		t.Fatalf("focus after palette focus command = %v, want %v", got, want)
	}
	if got, want := model.activeChannelState().composer.text, "draft text"; got != want {
		t.Fatalf("composer text after focus command = %q, want %q", got, want)
	}
	if model.activeChannelState().composer.replyTo == nil || *model.activeChannelState().composer.replyTo != beforeReply {
		t.Fatalf("replyTo after focus command = %#v, want %#v", model.activeChannelState().composer.replyTo, beforeReply)
	}
}

func TestCommandPaletteAndKeyboardShortcutsClearAndReconnect(t *testing.T) {
	client := livechattest.NewFake(1)
	model := newLiveModelWithClock("example", config.Default(), client, nil)
	state := model.activeChannelState()
	state.timeline.seedSettled(numberedMockMessages("example", 3))
	state.composer.text = "draft text"
	state.composer.replyTo = replyContextFromMessage(state.timeline.messages[1])
	beforeReply := *state.composer.replyTo
	model.focus = focusComposer

	updated, _ := model.Update(tea.KeyPressMsg{Code: 'p', Mod: tea.ModCtrl})
	model = updated.(shellModel)
	updated, _ = model.Update(tea.KeyPressMsg{Text: string([]rune("clear local"))})
	model = updated.(shellModel)
	updated, cmd := model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	model = updated.(shellModel)
	if cmd != nil {
		t.Fatalf("clear local command returned command %#v, want nil", cmd)
	}
	if got := len(model.activeChannelState().timeline.messages); got != 0 {
		t.Fatalf("messages after palette clear = %d, want 0", got)
	}
	if got, want := model.activeChannelState().composer.text, "draft text"; got != want {
		t.Fatalf("composer text after palette clear = %q, want %q", got, want)
	}
	if model.activeChannelState().composer.replyTo == nil || *model.activeChannelState().composer.replyTo != beforeReply {
		t.Fatalf("replyTo after palette clear = %#v, want %#v", model.activeChannelState().composer.replyTo, beforeReply)
	}

	// ctrl+l asks before discarding the backlog; see
	// TestClearChatAsksBeforeDiscardingHistory. The palette entry above does
	// not, because choosing it from a list is already deliberate.
	model.activeChannelState().timeline.seedSettled(numberedMockMessages("example", 2))
	updated, cmd = model.Update(tea.KeyPressMsg{Code: 'l', Mod: tea.ModCtrl})
	model = updated.(shellModel)
	if cmd != nil {
		t.Fatalf("ctrl+l returned command %#v, want nil", cmd)
	}
	updated, cmd = model.Update(tea.KeyPressMsg{Code: 'l', Mod: tea.ModCtrl})
	model = updated.(shellModel)
	if cmd != nil {
		t.Fatalf("confirming ctrl+l returned command %#v, want nil", cmd)
	}
	if got := len(model.activeChannelState().timeline.messages); got != 0 {
		t.Fatalf("messages after confirmed ctrl+l = %d, want 0", got)
	}

	updated, _ = model.Update(tea.KeyPressMsg{Code: 'p', Mod: tea.ModCtrl})
	model = updated.(shellModel)
	updated, _ = model.Update(tea.KeyPressMsg{Text: string([]rune("reconnect"))})
	model = updated.(shellModel)
	updated, cmd = model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	model = updated.(shellModel)
	if cmd == nil {
		t.Fatal("palette reconnect returned nil command, want reconnect command")
	}
	if model.overlays.active == overlayPalette {
		t.Fatal("palette open after reconnect execute = true, want false")
	}
	if got, want := model.activeChannelState().status.Status, livechat.ConnectionReconnecting; got != want {
		t.Fatalf("status after reconnect request = %q, want %q", got, want)
	}
	updated, _ = model.Update(cmd().(reconnectCompletedMsg))
	model = updated.(shellModel)
	if got, want := client.ReconnectCount(), 1; got != want {
		t.Fatalf("reconnect count = %d, want %d", got, want)
	}
	if got, want := model.activeChannelState().status.Status, livechat.ConnectionConnecting; got != want {
		t.Fatalf("status after reconnect completion = %q, want %q", got, want)
	}
	if !strings.Contains(model.activeChannelState().status.Detail, "waiting for Twitch IRC") {
		t.Fatalf("status detail after reconnect completion = %q, want waiting feedback", model.activeChannelState().status.Detail)
	}

	updated, cmd = model.Update(tea.KeyPressMsg{Code: 'r', Mod: tea.ModCtrl})
	model = updated.(shellModel)
	if cmd == nil {
		t.Fatal("ctrl+r returned nil command, want reconnect command")
	}
	updated, _ = model.Update(cmd().(reconnectCompletedMsg))
	model = updated.(shellModel)
	if got, want := client.ReconnectCount(), 2; got != want {
		t.Fatalf("reconnect count after ctrl+r = %d, want %d", got, want)
	}
	if got, want := model.activeChannelState().composer.text, "draft text"; got != want {
		t.Fatalf("composer text after reconnect = %q, want %q", got, want)
	}
	if model.activeChannelState().composer.replyTo == nil || *model.activeChannelState().composer.replyTo != beforeReply {
		t.Fatalf("replyTo after reconnect = %#v, want %#v", model.activeChannelState().composer.replyTo, beforeReply)
	}

	mockModel := newMockModel("example", config.Default())
	updated, cmd = mockModel.Update(tea.KeyPressMsg{Code: 'r', Mod: tea.ModCtrl})
	mockModel = updated.(shellModel)
	if cmd != nil {
		t.Fatalf("unsupported ctrl+r returned command %#v, want nil", cmd)
	}
	if got, want := mockModel.activeChannelState().status.Status, livechat.ConnectionConnected; got != want {
		t.Fatalf("unsupported reconnect status = %q, want preserved %q", got, want)
	}
	if !strings.Contains(mockModel.activeChannelState().status.Detail, "unavailable") {
		t.Fatalf("unsupported reconnect detail = %q, want unavailable guidance", mockModel.activeChannelState().status.Detail)
	}
}

func TestCommandPaletteRevealProgressesThenSettles(t *testing.T) {
	cfg := config.Default()
	cfg.UI.AnimationMode = "fast"
	model := newMockModel("alpha", cfg)
	model.width, model.height = 88, 18

	updated, _ := model.Update(tea.KeyPressMsg{Code: 'p', Mod: tea.ModCtrl})
	model = updated.(shellModel)
	if model.overlays.active != overlayPalette {
		t.Fatal("palette open = false, want true")
	}

	partial := ansi.Strip(model.View().Content)
	if strings.Contains(partial, "Focus composer") {
		t.Fatalf("palette view fully revealed on first frame, want a partial typewriter reveal:\n%s", partial)
	}

	now := time.Now()
	for i := 0; i < 200 && !model.frames.paletteRevealSeq.Done(); i++ {
		now = now.Add(50 * time.Millisecond)
		updated, _ = model.Update(frameMsg{At: now})
		model = updated.(shellModel)
	}
	settled := ansi.Strip(model.View().Content)
	if !strings.Contains(settled, "Focus composer") {
		t.Fatalf("palette view never fully revealed after ticking:\n%s", settled)
	}
}

func TestCommandPaletteFullyRevealedImmediatelyWhenAnimationOff(t *testing.T) {
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	model := newMockModel("alpha", cfg)
	model.width, model.height = 88, 18

	updated, _ := model.Update(tea.KeyPressMsg{Code: 'p', Mod: tea.ModCtrl})
	model = updated.(shellModel)
	if !strings.Contains(ansi.Strip(model.View().Content), "Focus composer") {
		t.Fatalf("palette view not fully revealed with animation off:\n%s", ansi.Strip(model.View().Content))
	}
}
