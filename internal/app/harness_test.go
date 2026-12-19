package app

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/worxbend/twi/internal/app/chrome"
	"github.com/worxbend/twi/internal/app/timeline"
	"github.com/worxbend/twi/internal/app/widget"
	"github.com/worxbend/twi/internal/broadcast"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/livechat"
	"github.com/worxbend/twi/internal/livechat/livechattest"
	"github.com/worxbend/twi/internal/reveal"
	"github.com/worxbend/twi/internal/twitch"
)

// maxRunSteps bounds shellHarness.run. A command chain still producing
// messages after this many steps is rescheduling itself (a ticker or a
// stream read), and following it further would hang the test.
const maxRunSteps = 64

// statusLineReadWidth is the width shellHarness.statusLine renders at.
const statusLineReadWidth = 240

// shellHarness drives a shellModel the way the Bubble Tea runtime does and
// reads back what a user can observe. Tests written against it survive a
// split of shellModel or channelState: only the readers below change.
// internal/archtest counts the direct model access it replaces (the
// test-coupling budgets).
type shellHarness struct {
	t testing.TB
	m shellModel
	// delivered records every message run fed back to Update, in order,
	// including ones the runtime acts on and the model ignores (tea.RawMsg).
	delivered []tea.Msg
}

func newHarness(t testing.TB, model shellModel) *shellHarness {
	t.Helper()
	return &shellHarness{t: t, m: model}
}

func newMockHarness(t testing.TB, channel string, cfg config.Config, clock reveal.Clock) *shellHarness {
	t.Helper()
	return &shellHarness{t: t, m: newMockModelWithClock(channel, cfg.Shell(), clock)}
}

func newLiveHarness(t testing.TB, channel string, cfg config.Config, client livechat.Source) *shellHarness {
	t.Helper()
	return newLiveHarnessWithClock(t, channel, cfg, client, nil)
}

func newLiveHarnessWithClock(t testing.TB, channel string, cfg config.Config, client livechat.Source, clock reveal.Clock) *shellHarness {
	t.Helper()
	return &shellHarness{t: t, m: newLiveModelWithClock(channel, cfg, client, clock)}
}

func newLiveHarnessWithOptions(t testing.TB, channel string, cfg config.Config, clock reveal.Clock, opts ClientOptions) *shellHarness {
	t.Helper()
	return &shellHarness{t: t, m: newLiveModelWithClockAndOptions(channel, cfg.Shell(), nil, clock, opts)}
}

// newSourceHarness is a live shell on #example over source, built with opts.
func newSourceHarness(t testing.TB, source livechat.Source, opts ClientOptions) *shellHarness {
	t.Helper()
	return &shellHarness{t: t, m: newLiveModelWithClockAndOptions("example", defaultShell(), source, nil, opts)}
}

// mustShell is the one cast from tea.Model back to shellModel in the app
// tests. shellModel.Update always returns a shellModel, so a mismatch is a
// broken invariant, not a test failure: it panics naming the dynamic type.
func mustShell(model tea.Model) shellModel {
	shell, ok := model.(shellModel)
	if !ok {
		panic(fmt.Sprintf("tea.Model is %T, want shellModel", model))
	}
	return shell
}

// send delivers one message to Update and keeps the resulting model.
func (h *shellHarness) send(msg tea.Msg) tea.Cmd {
	h.t.Helper()
	updated, cmd := h.m.Update(msg)
	h.m = mustShell(updated)
	return cmd
}

// press delivers keys in order. The commands they return are batched so
// none is lost; a single key's command comes back unchanged.
func (h *shellHarness) press(keys ...tea.KeyPressMsg) tea.Cmd {
	h.t.Helper()
	cmds := make([]tea.Cmd, 0, len(keys))
	for _, key := range keys {
		cmds = append(cmds, h.send(key))
	}
	return tea.Batch(cmds...)
}

// typeText delivers text as a single key press, as Bubble Tea does for runes
// or pasted words in tests.
func (h *shellHarness) typeText(text string) tea.Cmd {
	h.t.Helper()
	return h.send(tea.KeyPressMsg{Text: text})
}

// resize delivers a window-size change.
func (h *shellHarness) resize(width, height int) tea.Cmd {
	h.t.Helper()
	return h.send(tea.WindowSizeMsg{Width: width, Height: height})
}

// run executes cmd as the runtime would: each message it yields goes back
// through Update, batches are flattened, and the commands those updates
// return are followed in turn. The test fails when the chain is still going
// after maxRunSteps commands.
func (h *shellHarness) run(cmd tea.Cmd) {
	h.t.Helper()
	pending := []tea.Cmd{cmd}
	for steps := 0; len(pending) > 0; steps++ {
		if steps == maxRunSteps {
			h.t.Fatalf("run: commands still pending after %d steps; one keeps rescheduling itself", maxRunSteps)
		}
		next := pending[0]
		pending = pending[1:]
		if next == nil {
			continue
		}
		switch msg := next().(type) {
		case nil:
			// The command finished without a message to deliver.
		case tea.BatchMsg:
			pending = append(pending, msg...)
		default:
			h.delivered = append(h.delivered, msg)
			pending = append(pending, h.send(msg))
		}
	}
}

// view is the current frame without terminal styling.
func (h *shellHarness) view() string {
	return ansi.Strip(h.m.View().Content)
}

// chatRows is the styled chat pane, one string per row, for assertions on
// the backgrounds that view() strips.
func (h *shellHarness) chatRows() []string {
	return chatRows(h.m, h.m.layout())
}

// chatRows styles every visible chat row of the active channel. View renders
// only the scrolled window; tests use the whole pane.
func chatRows(m shellModel, layout shellLayout) []string {
	active := activeChannelState(m)
	rowWidth := chatRowWidth(layout)
	if chatContentTooNarrow(layout) {
		return []string{tooNarrowChatRow(m, rowWidth)}
	}
	if m.channels.empty() {
		return noChannelRows(m, rowWidth)
	}
	blocks := visibleChatRowBlocks(m, layout)

	rows := styleChatRowWindow(m, blocks, rowWidth, 0, -1)
	if len(rows) == 0 && active.messageFilters.Active() {
		rows = append(rows, widget.BackgroundStyledLine(emptyFilterRow(m, rowWidth), m.theme.Background))
	}
	return rows
}

// assertFits checks the current frame against the last window size.
func (h *shellHarness) assertFits() {
	h.t.Helper()
	assertViewFits(h.t, h.view(), h.m.width, h.m.height)
}

func (h *shellHarness) focus() shellFocus {
	return h.m.focus
}

func (h *shellHarness) composer() string {
	return activeChannelState(h.m).composer.text
}

func (h *shellHarness) setComposer(text string) {
	state := activeChannelState(h.m)
	state.composer.text = text
	state.composer.cursorFromEnd = 0
}

func (h *shellHarness) reply() *composerReplyContext {
	return activeChannelState(h.m).composer.replyTo
}

func (h *shellHarness) setReply(reply *composerReplyContext) {
	activeChannelState(h.m).composer.replyTo = reply
}

func (h *shellHarness) sending() *sendPipeline {
	return &activeChannelState(h.m).sending
}

func (h *shellHarness) filters() *timeline.MessageFilterSet {
	return &activeChannelState(h.m).messageFilters
}

func (h *shellHarness) revealLen() int {
	return activeChannelState(h.m).timeline.revealQueue.Len()
}

func (h *shellHarness) messages() []twitch.ChatMessage {
	return activeChannelState(h.m).timeline.messages
}

// notice is the notice text the status line shows for the active channel:
// the channel's own notice, then the shell's, joined as the status line
// joins them.
func (h *shellHarness) notice() string {
	var texts []string
	channelNotice := h.m.channels.activeState().composer.notice
	for _, notice := range widget.LiveNotices(h.m.frames.lastFrameAt, channelNotice, h.m.settings.notice) {
		texts = append(texts, notice.Text)
	}
	return strings.Join(texts, " | ")
}

// statusLine is the status line without terminal styling, wide enough that
// no optional segment is dropped.
func (h *shellHarness) statusLine() string {
	return ansi.Strip(h.statusLineAt(statusLineReadWidth))
}

// statusLineAt is the styled status line at width.
func (h *shellHarness) statusLineAt(width int) string {
	return statusLine(h.m, width)
}

// harnessStatusSnapshot is what the status bar shows for h right now.
func harnessStatusSnapshot(h *shellHarness) chrome.StatusSnapshot {
	return h.m.statusSnapshot()
}

func (h *shellHarness) scroll() int {
	return activeChannelState(h.m).timeline.scrollOffset
}

// status is the active channel's connection state, or the empty state's
// while nothing is open.
func (h *shellHarness) status() livechat.ConnectionState {
	return activeChannelState(h.m).status
}

// openOverlays lists every overlay the shell reports open.
func (h *shellHarness) openOverlays() []overlayKind {
	if h.m.overlays.active == overlayNone {
		return nil
	}
	return []overlayKind{h.m.overlays.active}
}

// overlayOpen reports whether kind is the overlay the shell has open.
func (h *shellHarness) overlayOpen(kind overlayKind) bool {
	return slices.Contains(h.openOverlays(), kind)
}

// channel returns the named channel's state, or nil when the shell has none.
func (h *shellHarness) channel(name string) *channelState {
	return h.m.channels.states[twitch.ChannelKey(name)]
}

// Package-level harness helpers keep shellHarness within the 25-method budget
// while still shielding tests from shellModel and channelState internals.

// focusComposerByKey enters the composer the way a user does, with the insert
// key i from the chat pane or the sidebar. The test fails when the composer
// already has focus, where i would be typed into the draft, or when the key
// does not reach it (an overlay, the splash or a pending leader took it).
func focusComposerByKey(h *shellHarness) {
	h.t.Helper()
	if h.focus() == focusComposer {
		h.t.Fatal("focusComposerByKey: the composer already has focus; i would be typed into the draft")
	}
	h.press(tea.KeyPressMsg{Text: "i"})
	if got := h.focus(); got != focusComposer {
		h.t.Fatalf("focus after i = %v, want the composer", got)
	}
}

// leaveComposerByKey returns from the composer to the chat pane with esc,
// keeping the draft. The test fails unless the composer had focus, because
// esc in the chat pane drops the reply target instead, and unless esc
// reached the chat pane (an open @mention strip takes the first esc).
func leaveComposerByKey(h *shellHarness) {
	h.t.Helper()
	if got := h.focus(); got != focusComposer {
		h.t.Fatalf("leaveComposerByKey: focus = %v, want the composer; esc does something else elsewhere", got)
	}
	h.press(tea.KeyPressMsg{Code: tea.KeyEscape})
	if got := h.focus(); got != focusChat {
		h.t.Fatalf("focus after esc = %v, want chat", got)
	}
}

// focusSidebarByKey tabs to the sidebar, from the chat pane through the
// composer, as a user does. The test fails when tab does not reach it, most
// often because the sidebar is not on screen and tab skips it.
func focusSidebarByKey(h *shellHarness) {
	h.t.Helper()
	for range 2 {
		if h.focus() == focusSidebar {
			return
		}
		h.press(tea.KeyPressMsg{Code: tea.KeyTab})
	}
	if got := h.focus(); got != focusSidebar {
		h.t.Fatalf("focus after tab = %v, want the sidebar", got)
	}
}

func harnessActiveChannel(h *shellHarness) string {
	return activeChannelName(h.m)
}

// harnessChannelNames lists the open channels in tab order.
func harnessChannelNames(h *shellHarness) []string {
	return h.m.channels.channelNames()
}

// harnessDraw renders one frame as the runtime does, styling kept.
// Benchmarks use it where view() would add the cost of stripping.
func harnessDraw(h *shellHarness) tea.View {
	return h.m.View()
}

// harnessActivePill is label drawn as the active tab: the one pill on the
// accent fill, in bold. The pill text alone does not say which tab is
// active, so tests look for its styling in the raw frame.
func harnessActivePill(h *shellHarness, label string) string {
	return widget.StyledText(label, h.m.theme.focus.pillFG, tokens(h.m).Accent, true)
}

// harnessShowsActiveTab reports whether the frame draws label as the active
// tab.
func harnessShowsActiveTab(h *shellHarness, label string) bool {
	return strings.Contains(harnessDraw(h).Content, harnessActivePill(h, label))
}

// harnessLayout is the pane layout of the current window size: the pane
// widths and heights a test asserts on, and what a mouse hit-test reads to
// map a screen row to chat content.
func harnessLayout(h *shellHarness) shellLayout {
	return h.m.layout()
}

// harnessComposer is the composer as the current layout draws it, styled.
func harnessComposer(h *shellHarness) string {
	return composerView(h.m, h.m.layout())
}

// harnessDashboardRows is the dashboard frame before View paints the canvas.
// A frame the layout sized exactly takes the paint fast path; any other goes
// to the clipping fallback.
func harnessDashboardRows(h *shellHarness) string {
	panel, _ := overlayPanelFor(h.m.overlays.active)
	return dashboardRows(h.m, h.m.layout(), panel)
}

func harnessReplyTargetID(h *shellHarness) string {
	if reply := h.reply(); reply != nil {
		return reply.MessageID
	}
	return ""
}

func harnessUnreadCount(h *shellHarness, name string) int {
	if state := h.channel(name); state != nil {
		return state.timeline.unread
	}
	return 0
}

func harnessLeftClick(h *shellHarness, x, y int) tea.Cmd {
	h.t.Helper()
	return h.send(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
}

func harnessWheel(h *shellHarness, x, y int, button tea.MouseButton) tea.Cmd {
	h.t.Helper()
	return h.send(tea.MouseWheelMsg{X: x, Y: y, Button: button})
}

func harnessSeedSettled(h *shellHarness, messages []twitch.ChatMessage) {
	activeChannelState(h.m).timeline.seedSettled(messages)
}

// harnessChatWindow is the reference chat window over rows, every styled
// chat row (chatRows): visibleRows, except that a gap row atop the window
// gives its place to the row above it.
func harnessChatWindow(h *shellHarness, rows []string, scrollOffset int) []string {
	layout := harnessLayout(h)
	window := visibleRows(rows, layout.chat.contentHeight, scrollOffset)
	start := chatWindowStart(len(rows), layout.chat.contentHeight, scrollOffset)
	gap := widget.BackgroundSpaces(chatRowWidth(layout), h.m.theme.Surface)
	if h.m.channels.empty() || len(window) == 0 || start == 0 || window[0] != gap {
		return window
	}
	return append([]string{rows[start-1]}, window[1:]...)
}

func harnessSetScroll(h *shellHarness, offset int) {
	activeChannelState(h.m).timeline.scrollOffset = offset
}

// harnessUseSource swaps the shell's chat source for source, and its sender
// for source when it can send, as a live shell built over source has them.
func harnessUseSource(h *shellHarness, source livechat.Source) {
	h.m.services.client = source
	h.m.services.sender, _ = source.(livechat.Sender)
}

// harnessDropReveals discards the active channel's in-flight reveals, so
// every message renders settled.
func harnessDropReveals(h *shellHarness) {
	activeChannelState(h.m).timeline.dropReveals()
}

// harnessColdDraw drops the active channel's row cache and every chat
// viewport, then draws: the frame a warm one must match.
func harnessColdDraw(h *shellHarness) string {
	activeChannelState(h.m).timeline.rowCache = newChatRowCache()
	invalidateChatViewports(&h.m)
	return harnessDraw(h).Content
}

func harnessActiveRoster(h *shellHarness) *timeline.Roster {
	return activeChannelState(h.m).roster
}

func harnessChatText(h *shellHarness) string {
	return ansi.Strip(strings.Join(h.chatRows(), "\n"))
}

// harnessChannelNotice is the active channel's own notice, with its kind,
// before the status line merges it with the shell's.
func harnessChannelNotice(h *shellHarness) widget.StatusNotice {
	return activeChannelState(h.m).composer.notice
}

// The helpers below are the only test code that knows how stream info, the
// category picker, and stream markers store their fields, so a change to
// that layout stops here.

// loadStreamInfo delivers a successful channel-info load, as Helix would.
func loadStreamInfo(m *shellModel, info broadcast.ChannelInfo) {
	onStreamInfoLoaded(m, streamInfoLoadedMsg{info: info})
}

// setStreamInfoCategory sets the Category field's name and Twitch game ID,
// which the category picker always sets together.
func setStreamInfoCategory(m *shellModel, name, gameID string) {
	m.streamInfo.values[streamInfoFieldCategory] = name
	m.streamInfo.categoryGameID = gameID
}

// setStreamInfoValue sets a Stream Info field's working value, as a committed
// edit does.
func setStreamInfoValue(m *shellModel, field streamInfoField, value string) {
	m.streamInfo.values[field] = value
}

// streamInfoValue is a Stream Info field's working (possibly unsaved) value.
func streamInfoValue(m shellModel, field streamInfoField) string {
	return m.streamInfo.values[field]
}

// streamInfoCategoryGameID is the Twitch game ID behind the Category field.
func streamInfoCategoryGameID(m shellModel) string {
	return m.streamInfo.categoryGameID
}

// streamInfoLoadError is the user-facing text of the last failed load.
func streamInfoLoadError(m shellModel) string {
	return m.streamInfo.load.err
}

// streamInfoSaved reports whether the last save sent changes and succeeded.
func streamInfoSaved(m shellModel) bool {
	return m.streamInfo.save.status == asyncSucceeded
}

// selectStreamInfoField moves the highlight to field, as the list keys do.
func selectStreamInfoField(m *shellModel, field streamInfoField) {
	m.streamInfo.selected = field
}

// streamInfoSelected is the highlighted Stream Info field.
func streamInfoSelected(m shellModel) streamInfoField {
	return m.streamInfo.selected
}

// streamInfoEditing reports whether a field editor is open.
func streamInfoEditing(m shellModel) bool {
	return m.streamInfo.editing
}

// streamInfoEditorText is the text in the open field editor, before commit.
func streamInfoEditorText(m shellModel) string {
	return m.streamInfo.editor.String()
}

// knownBroadcasterID is the Twitch user ID the broadcast session has cached.
func knownBroadcasterID(m shellModel) string {
	return m.services.broadcast.KnownSelfID()
}

// categoryPickerResults is the latest category search the picker kept.
func categoryPickerResults(m shellModel) []broadcast.Game {
	return m.overlays.categoryPicker.results
}

// setCategoryPickerResults plants the rows and highlight the picker draws.
// selected may sit past the last row: commit uses the drawn row, not the raw index.
func setCategoryPickerResults(m *shellModel, results []broadcast.Game, selected int) {
	m.overlays.categoryPicker.results = results
	m.overlays.categoryPicker.Selected = selected
}

// setLoadedStreamMarkers shows markers as a finished Misc-tab load does.
// loaded is set so the list is drawn instead of the not-yet-loaded placeholder.
func setLoadedStreamMarkers(m *shellModel, markers []broadcast.StreamMarker, selected int) {
	m.markers.loaded = true
	m.markers.markers = markers
	m.markers.selected = selected
}

// setStreamMarkerCreateError shows a finished create that failed with message.
func setStreamMarkerCreateError(m *shellModel, message string) {
	m.markers.loaded = true
	m.markers.create = failedResult(message)
}

// setStreamMarkerCreated shows a finished create that succeeded.
func setStreamMarkerCreated(m *shellModel) {
	m.markers.loaded = true
	m.markers.create = asyncResult{status: asyncSucceeded}
}

func TestShellHarnessRunFlattensBatchesAndFeedsMessagesBack(t *testing.T) {
	h := newMockHarness(t, "example", config.Default(), nil)

	h.run(tea.Batch(
		func() tea.Msg { return tea.WindowSizeMsg{Width: 48, Height: 10} },
		func() tea.Msg { return tea.KeyPressMsg{Code: tea.KeyTab} },
	))

	if got, want := h.focus(), focusComposer; got != want {
		t.Fatalf("focus after batched tab = %v, want %v", got, want)
	}
	assertViewFits(t, h.view(), 48, 10)
}

func TestShellHarnessReadersFollowTheActiveChannel(t *testing.T) {
	h := newLiveHarness(t, "example", config.Default(), livechattest.NewFake(1))
	h.channel("example").timeline.seedSettled(numberedMockMessages("example", 12))
	h.resize(72, 13)
	h.assertFits()

	h.press(tea.KeyPressMsg{Text: "r"})
	if reply := h.reply(); reply == nil || reply.MessageID != "mock-11" {
		t.Fatalf("reply() = %#v, want latest message mock-11", reply)
	}

	h.press(tea.KeyPressMsg{Code: tea.KeyTab}, tea.KeyPressMsg{Code: tea.KeyPgUp})
	if h.scroll() == 0 {
		t.Fatal("scroll() = 0 after page up, want non-zero")
	}
}
