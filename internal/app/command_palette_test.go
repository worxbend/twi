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
	last := len(visibleCommandPaletteCommands(model)) - 1
	if last < 1 {
		t.Fatalf("palette shows %d commands, want at least 2 for a wrap test", last+1)
	}

	model, _ = handleCommandPaletteKey(model, tea.KeyPressMsg{Code: tea.KeyUp})
	if model.overlays.palette.Selected != last {
		t.Fatalf("up from the first row = %d, want %d (the last row)", model.overlays.palette.Selected, last)
	}
	model, _ = handleCommandPaletteKey(model, tea.KeyPressMsg{Code: tea.KeyDown})
	if model.overlays.palette.Selected != 0 {
		t.Fatalf("down from the last row = %d, want 0", model.overlays.palette.Selected)
	}
	model, _ = handleCommandPaletteKey(model, tea.KeyPressMsg{Code: tea.KeyTab})
	if model.overlays.palette.Selected != 1 {
		t.Fatalf("tab = %d, want 1 (tab moves like down)", model.overlays.palette.Selected)
	}
}

// TestEveryPaletteCommandHasARun guards the command registry: run is the
// row's action, and a row without one would panic when chosen.
func TestEveryPaletteCommandHasARun(t *testing.T) {
	model := openPaletteModel(t)
	for _, command := range commandPaletteCommands(model) {
		if command.run == nil {
			t.Errorf("palette command %q has no run", command.title)
		}
	}
}

func TestCommandPaletteTypingFiltersAndReturnsToTheTopRow(t *testing.T) {
	model := openPaletteModel(t)
	model.overlays.palette.Selected = 3

	for _, r := range "quit" {
		model, _ = handleCommandPaletteKey(model, tea.KeyPressMsg{Text: string([]rune{r})})
	}
	if model.overlays.palette.Query != "quit" {
		t.Fatalf("query = %q, want %q", model.overlays.palette.Query, "quit")
	}
	if model.overlays.palette.Selected != 0 {
		t.Fatalf("selected after typing = %d, want 0", model.overlays.palette.Selected)
	}
	commands := visibleCommandPaletteCommands(model)
	if len(commands) == 0 || commands[0].action != "quit" {
		t.Fatalf("filtered commands = %#v, want the quit command first", commands)
	}
}

func TestCommandPaletteSpaceTypesIntoTheQuery(t *testing.T) {
	model := openPaletteModel(t)
	for _, r := range "open" {
		model, _ = handleCommandPaletteKey(model, tea.KeyPressMsg{Text: string([]rune{r})})
	}
	model, _ = handleCommandPaletteKey(model, tea.KeyPressMsg{Code: tea.KeySpace})
	if model.overlays.palette.Query != "open " {
		t.Fatalf("query after space = %q, want %q", model.overlays.palette.Query, "open ")
	}
}

func TestCommandPaletteBackspaceRemovesAWholeRune(t *testing.T) {
	model := openPaletteModel(t)
	model.overlays.palette.Query = "pog🎉"

	model, _ = handleCommandPaletteKey(model, tea.KeyPressMsg{Code: tea.KeyBackspace})
	if model.overlays.palette.Query != "pog" {
		t.Fatalf("query after backspace = %q, want %q (the whole emoji removed)", model.overlays.palette.Query, "pog")
	}
	model, _ = handleCommandPaletteKey(model, tea.KeyPressMsg{Code: 'h', Mod: tea.ModCtrl})
	if model.overlays.palette.Query != "po" {
		t.Fatalf("query after ctrl+h = %q, want %q", model.overlays.palette.Query, "po")
	}
	model, _ = handleCommandPaletteKey(model, tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl})
	if model.overlays.palette.Query != "" {
		t.Fatalf("query after ctrl+u = %q, want empty", model.overlays.palette.Query)
	}
}

// TestCommandPaletteClampsAnOutOfRangeSelection covers the palette's extra
// step over the other pickers: whatever key arrives, the highlight is pulled
// back inside the result list afterwards. A click in the palette pane can
// leave the highlight past the end of a list that has since been filtered
// down, and this is what rescues it.
func TestCommandPaletteClampsAnOutOfRangeSelection(t *testing.T) {
	model := openPaletteModel(t)
	model.overlays.palette.Query = "quit"
	matches := len(visibleCommandPaletteCommands(model))
	if matches == 0 {
		t.Fatal("no commands match \"quit\", want at least one")
	}
	model.overlays.palette.Selected = matches + 50

	// Left is not a palette key, so nothing but the clamp can move the
	// highlight here.
	model, _ = handleCommandPaletteKey(model, tea.KeyPressMsg{Code: tea.KeyLeft})
	if model.overlays.palette.Selected != matches-1 {
		t.Fatalf("selected after clamp = %d, want %d (the last matching row)", model.overlays.palette.Selected, matches-1)
	}
}

func TestCommandPaletteEscAndEnterStillEndTheOverlay(t *testing.T) {
	model := openPaletteModel(t)
	model.overlays.palette.Query = "not a command that exists"
	updated, _ := handleCommandPaletteKey(model, tea.KeyPressMsg{Code: tea.KeyEsc})
	if updated.overlays.active == overlayPalette || updated.overlays.palette.Query != "" {
		t.Fatalf("palette after esc = %#v, want closed and empty", updated.overlays.palette)
	}

	model = openPaletteModel(t)
	model.focus = focusChat
	for _, r := range "focus composer" {
		if r == ' ' {
			model, _ = handleCommandPaletteKey(model, tea.KeyPressMsg{Code: tea.KeySpace})
			continue
		}
		model, _ = handleCommandPaletteKey(model, tea.KeyPressMsg{Text: string([]rune{r})})
	}
	model, _ = handleCommandPaletteKey(model, tea.KeyPressMsg{Code: tea.KeyEnter})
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
	if got, want := model.overlays.palette.Query, "gamma"; got != want {
		t.Fatalf("palette query = %q, want %q", got, want)
	}
	commands := visibleCommandPaletteCommands(model)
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
	if got, want := activeChannelName(model), "gamma"; got != want {
		t.Fatalf("active channel = %q, want %q", got, want)
	}
}

func TestCommandPaletteFilteringDoesNotMutateComposerReplyOrSelection(t *testing.T) {
	model := newMockModel("example", config.Default())
	activeChannelState(model).timeline.seedSettled(numberedMockMessages("example", 4))
	model.focus = focusComposer
	activeChannelState(model).composer.text = "draft text"
	activeChannelState(model).composer.replyTo = replyContextFromMessage(activeChannelState(model).timeline.messages[2])
	beforeReply := *activeChannelState(model).composer.replyTo

	updated, _ := model.Update(tea.KeyPressMsg{Code: 'p', Mod: tea.ModCtrl})
	model = updated.(shellModel)
	updated, cmd := model.Update(tea.KeyPressMsg{Text: string([]rune("help"))})
	model = updated.(shellModel)
	if cmd != nil {
		t.Fatalf("palette filter returned command %#v, want nil", cmd)
	}
	if got, want := activeChannelState(model).composer.text, "draft text"; got != want {
		t.Fatalf("composer text after palette filter = %q, want %q", got, want)
	}
	if got, want := model.overlays.palette.Query, "help"; got != want {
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
	if got, want := activeChannelState(model).composer.text, "draft text"; got != want {
		t.Fatalf("composer text after palette esc = %q, want %q", got, want)
	}
	if activeChannelState(model).composer.replyTo == nil || *activeChannelState(model).composer.replyTo != beforeReply {
		t.Fatalf("replyTo after palette esc = %#v, want %#v", activeChannelState(model).composer.replyTo, beforeReply)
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
	if got, want := activeChannelState(model).composer.text, "draft text"; got != want {
		t.Fatalf("composer text after focus command = %q, want %q", got, want)
	}
	if activeChannelState(model).composer.replyTo == nil || *activeChannelState(model).composer.replyTo != beforeReply {
		t.Fatalf("replyTo after focus command = %#v, want %#v", activeChannelState(model).composer.replyTo, beforeReply)
	}
}

func liveModelWithComposerDraft(t *testing.T) (shellModel, *livechattest.Fake, composerReplyContext) {
	t.Helper()
	client := livechattest.NewFake(1)
	model := newLiveModelWithClock("example", config.Default(), client, nil)
	state := activeChannelState(model)
	state.timeline.seedSettled(numberedMockMessages("example", 3))
	state.composer.text = "draft text"
	state.composer.replyTo = replyContextFromMessage(state.timeline.messages[1])
	model.focus = focusComposer
	return model, client, *state.composer.replyTo
}

func executePaletteQuery(model shellModel, query string) (shellModel, tea.Cmd) {
	updated, _ := model.Update(tea.KeyPressMsg{Code: 'p', Mod: tea.ModCtrl})
	model = updated.(shellModel)
	updated, _ = model.Update(tea.KeyPressMsg{Text: string([]rune(query))})
	model = updated.(shellModel)
	updated, cmd := model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	return updated.(shellModel), cmd
}

func TestPaletteClearLocalKeepsDraft(t *testing.T) {
	model, _, beforeReply := liveModelWithComposerDraft(t)
	model, cmd := executePaletteQuery(model, "clear local")
	if cmd != nil {
		t.Fatalf("clear local command returned command %#v, want nil", cmd)
	}
	if got := len(activeChannelState(model).timeline.messages); got != 0 {
		t.Fatalf("messages after palette clear = %d, want 0", got)
	}
	if got, want := activeChannelState(model).composer.text, "draft text"; got != want {
		t.Fatalf("composer text after palette clear = %q, want %q", got, want)
	}
	if activeChannelState(model).composer.replyTo == nil || *activeChannelState(model).composer.replyTo != beforeReply {
		t.Fatalf("replyTo after palette clear = %#v, want %#v", activeChannelState(model).composer.replyTo, beforeReply)
	}
}

// ctrl+l asks before discarding the backlog; see
// TestClearChatAsksBeforeDiscardingHistory. The palette clear does not,
// because choosing it from a list is already deliberate.
func TestCtrlLRequiresConfirm(t *testing.T) {
	model, _, _ := liveModelWithComposerDraft(t)
	activeChannelState(model).timeline.seedSettled(numberedMockMessages("example", 2))
	updated, cmd := model.Update(tea.KeyPressMsg{Code: 'l', Mod: tea.ModCtrl})
	model = updated.(shellModel)
	if cmd != nil {
		t.Fatalf("ctrl+l returned command %#v, want nil", cmd)
	}
	updated, cmd = model.Update(tea.KeyPressMsg{Code: 'l', Mod: tea.ModCtrl})
	model = updated.(shellModel)
	if cmd != nil {
		t.Fatalf("confirming ctrl+l returned command %#v, want nil", cmd)
	}
	if got := len(activeChannelState(model).timeline.messages); got != 0 {
		t.Fatalf("messages after confirmed ctrl+l = %d, want 0", got)
	}
}

func TestPaletteReconnect(t *testing.T) {
	model, client, _ := liveModelWithComposerDraft(t)
	model, cmd := executePaletteQuery(model, "reconnect")
	if cmd == nil {
		t.Fatal("palette reconnect returned nil command, want reconnect command")
	}
	if model.overlays.active == overlayPalette {
		t.Fatal("palette open after reconnect execute = true, want false")
	}
	if got, want := activeChannelState(model).status.Status, livechat.ConnectionReconnecting; got != want {
		t.Fatalf("status after reconnect request = %q, want %q", got, want)
	}
	updated, _ := model.Update(cmd().(reconnectCompletedMsg))
	model = updated.(shellModel)
	if got, want := client.ReconnectCount(), 1; got != want {
		t.Fatalf("reconnect count = %d, want %d", got, want)
	}
	if got, want := activeChannelState(model).status.Status, livechat.ConnectionConnecting; got != want {
		t.Fatalf("status after reconnect completion = %q, want %q", got, want)
	}
	if !strings.Contains(activeChannelState(model).status.Detail, "waiting for Twitch IRC") {
		t.Fatalf("status detail after reconnect completion = %q, want waiting feedback", activeChannelState(model).status.Detail)
	}
}

func TestCtrlRReconnectPreservesDraft(t *testing.T) {
	model, client, beforeReply := liveModelWithComposerDraft(t)
	model, cmd := executePaletteQuery(model, "reconnect")
	if cmd == nil {
		t.Fatal("palette reconnect returned nil command, want reconnect command")
	}
	updated, _ := model.Update(cmd().(reconnectCompletedMsg))
	model = updated.(shellModel)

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
	if got, want := activeChannelState(model).composer.text, "draft text"; got != want {
		t.Fatalf("composer text after reconnect = %q, want %q", got, want)
	}
	if activeChannelState(model).composer.replyTo == nil || *activeChannelState(model).composer.replyTo != beforeReply {
		t.Fatalf("replyTo after reconnect = %#v, want %#v", activeChannelState(model).composer.replyTo, beforeReply)
	}
}

func TestReconnectUnavailableInMock(t *testing.T) {
	mockModel := newMockModel("example", config.Default())
	updated, cmd := mockModel.Update(tea.KeyPressMsg{Code: 'r', Mod: tea.ModCtrl})
	mockModel = updated.(shellModel)
	if cmd != nil {
		t.Fatalf("unsupported ctrl+r returned command %#v, want nil", cmd)
	}
	if got, want := activeChannelState(mockModel).status.Status, livechat.ConnectionConnected; got != want {
		t.Fatalf("unsupported reconnect status = %q, want preserved %q", got, want)
	}
	if !strings.Contains(activeChannelState(mockModel).status.Detail, "unavailable") {
		t.Fatalf("unsupported reconnect detail = %q, want unavailable guidance", activeChannelState(mockModel).status.Detail)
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
