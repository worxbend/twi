package app

import (
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/rivo/uniseg"
	"github.com/worxbend/twi/internal/animation"
	"github.com/worxbend/twi/internal/render"
	"github.com/worxbend/twi/internal/theme"
	"github.com/worxbend/twi/internal/twitch"
)

const (
	// sidebarCloseAffordance marks the highlighted sidebar row as closable
	// with x (keyboard) or a click on the glyph itself (mouse).
	sidebarCloseAffordance = " ✕"

	noChannelHeadline      = "No channels open."
	emptyStateIndent       = "  "
	emptyStateScannerGlyph = "◆"
	emptyStateScannerWidth = 16
)

type shellFocus int

const (
	focusChat shellFocus = iota
	focusComposer
	focusSidebar
)

type composerReplyContext struct {
	MessageID string
	Author    string
	Text      string
}

type chatRowBlock struct {
	message         twitch.ChatMessage
	rows            []render.Row
	groupIndex      int // chatGroupCounter number; its parity picks the stripe
	separatorBefore bool
	// continuesGroup marks a message that follows another from the same
	// author, so LayoutGrouped can omit the repeated author header.
	continuesGroup bool
	// groupEnd marks the last block of a group, so its last rendered row
	// draws the rail's closing corner instead of a plain bar.
	groupEnd  bool
	animating bool
	// revealed marks a block whose rows are an in-progress animation frame
	// and must not be re-rendered from the message.
	revealed bool
}

// Minimum status bar widths at which each optional segment earns its room.
// Segments are dropped narrowest-first as the terminal shrinks, so every
// threshold is the width at which that segment starts to fit without pushing
// the channel name off the line.
const (
	statusWidthFullMetrics        = 96
	statusWidthCompactMetrics     = 60
	statusWidthChannelCount       = 26
	statusWidthUnreadCount        = 34
	statusWidthNotification       = 58
	statusWidthFilterSummary      = 46
	statusWidthFullFocusInfo      = 64
	statusWidthFocusOnly          = 42
	statusWidthSendFeedback       = 50
	statusWidthChannelDetail      = 34
	statusWidthDetailMultiChannel = 112
)

func (m shellModel) statusLine(width int) string {
	if width <= 0 {
		return ""
	}
	tokens := m.tokens()
	active := m.activeChannelState()
	channelCount := len(m.channels.channelNames())
	separator := " | "

	// The line is assembled as styled runs over a quiet surface: the channel
	// and its connection state carry the accent/semantic colors, telemetry
	// recedes through Muted to Faint, and only badges that demand attention
	// (live, recording, dropped messages, an armed confirmation) go solid.
	// Every conditional below mirrors the historical plain-text assembly
	// byte-for-byte, so width-budget behavior and the strings tests (and
	// users) match on are unchanged.
	runs := []run{{text: " ", foreground: tokens.Muted}}
	appendSegments := func(segments ...run) {
		runs = append(runs, segments...)
	}
	appendSeparated := func(segments ...run) {
		appendSegments(append([]run{separatorRun(separator, tokens)}, segments...)...)
	}

	if m.recorder != nil {
		if m.recorderError != nil {
			appendSegments(run{text: "HISTORY ERROR " + m.recorderError.Error(), foreground: tokens.OnError, background: tokens.Error, bold: true}, separatorRun(separator, tokens))
		} else {
			appendSegments(run{text: "HISTORY REC", foreground: tokens.OnSuccess, background: tokens.Success, bold: true}, separatorRun(separator, tokens))
		}
	}

	channelColor := tokens.Muted
	if !m.channels.empty() {
		channelColor = connectionStatusColor(active.status.Status, tokens)
	}
	if width >= statusWidthFullMetrics {
		appendSegments(m.statusMetricRuns(m.statusMetricParts(m.metricsNow(), m.debugRecording), tokens)...)
		appendSeparated()
	} else if width >= statusWidthCompactMetrics {
		parts := m.statusMetricParts(m.metricsNow(), m.debugRecording)
		appendSegments(m.statusMetricRuns(parts[:1], tokens)...)
		appendSeparated()
	}

	if m.channels.empty() {
		appendSegments(run{text: "no channel open", foreground: tokens.Muted, italic: true})
	} else {
		appendSegments(run{
			text:       fmt.Sprintf("#%s %s", active.name, active.status.Status),
			foreground: channelColor,
			bold:       true,
		})
	}
	if channelCount > 1 && width >= statusWidthChannelCount {
		appendSeparated(run{text: fmt.Sprintf("channels=%d", channelCount), foreground: tokens.Muted})
	}
	if totalUnread := m.channels.totalUnread(); totalUnread > 0 && width >= statusWidthUnreadCount {
		appendSeparated(run{text: fmt.Sprintf("unread=%d", totalUnread), foreground: tokens.Warning, bold: true})
	}
	// Dropped messages are shown unconditionally once any exist, at any width.
	// Chat quietly losing messages is exactly the thing a moderator must not
	// have to discover for themselves, so this outranks the decorations above
	// it in the same line.
	if dropped := m.droppedMessageCount(); dropped > 0 {
		appendSeparated(run{text: fmt.Sprintf("dropped=%d", dropped), foreground: tokens.OnError, background: tokens.Error, bold: true})
	}
	// The prompt is the whole point of the guard: an armed confirmation the
	// user cannot see is worse than no guard at all.
	if m.pendingClearChat {
		appendSeparated(run{text: "clear chat? ctrl+L again to confirm", foreground: tokens.Warning, bold: true})
	}
	if m.lastSystemNotification != nil && width >= statusWidthNotification {
		appendSeparated(run{text: "notify: " + systemNotificationSummary(*m.lastSystemNotification), foreground: tokens.Muted})
	}
	if summary := active.messageFilters.summary(); summary != "" && width >= statusWidthFilterSummary {
		appendSeparated(run{text: "filter=" + summary, foreground: tokens.Info})
	}
	if width >= statusWidthSendFeedback && active.sendFeedback != "" {
		appendSeparated(run{text: "send: " + active.sendFeedback, foreground: tokens.Muted})
	} else if width >= statusWidthChannelDetail && active.status.Detail != "" && (channelCount == 1 || width >= statusWidthDetailMultiChannel) {
		appendSegments(run{text: " - " + active.status.Detail, foreground: tokens.Faint})
	}
	if width >= statusWidthFullFocusInfo {
		appendSegments(run{text: fmt.Sprintf(" focus=%s animation=%s", m.focusName(), m.animationMode), foreground: tokens.Faint})
	} else if width >= statusWidthFocusOnly {
		appendSegments(run{text: fmt.Sprintf(" focus=%s", m.focusName()), foreground: tokens.Faint})
	}

	return renderRuns(width, tokens.Surface, runs...)
}

// statusMetricRuns styles the telemetry segments: LIVE and REC are solid
// badges in their semantic color (dimmed to a soft badge on the pulse's off
// beat), audience counts sit in Muted, and twi's own vitals recede to Faint.
// The single spaces joining segments take the following badge's background,
// which is what gives the badge its pill silhouette without changing the
// line's text.
func (m shellModel) statusMetricRuns(parts []statusMetric, tokens theme.Tokens) []run {
	runs := make([]run, 0, len(parts)*2)
	for index, part := range parts {
		if index > 0 {
			runs = append(runs, run{text: " ", foreground: tokens.Faint})
		}
		switch part.kind {
		case metricLive:
			runs = append(runs, liveBadgeRuns(part.text, m.activeChannelState().live, tokens)...)
		case metricRecording:
			solid := !strings.HasPrefix(part.text, "·")
			runs = append(runs, badgeTextRun(part.text, theme.KindError, solid, tokens))
		case metricCount:
			runs = append(runs, run{text: part.text, foreground: tokens.Muted})
		default:
			runs = append(runs, run{text: part.text, foreground: tokens.Faint})
		}
	}
	return runs
}

// liveBadgeRuns styles "LIVE 0:00" (or its pulsing "·LIVE" form, or OFFLINE):
// the badge word solid, the elapsed time beside it in the same hue.
func liveBadgeRuns(text string, live bool, tokens theme.Tokens) []run {
	if !live {
		return []run{{text: text, foreground: tokens.Muted, background: tokens.SurfaceHi, bold: true}}
	}
	word, rest, _ := strings.Cut(text, " ")
	solid := !strings.HasPrefix(word, "·")
	runs := []run{badgeTextRun(word, theme.KindError, solid, tokens)}
	if rest != "" {
		runs = append(runs, run{text: " " + rest, foreground: tokens.Error})
	}
	return runs
}

// badgeTextRun draws label as a solid kind-colored badge, or as the soft
// variant when solid is false (the pulse's dim beat). The label's own text
// never changes.
func badgeTextRun(label string, kind theme.Kind, solid bool, tokens theme.Tokens) run {
	if !solid {
		foreground, background := tokens.SoftBadge(kind)
		return run{text: label, foreground: foreground, background: background, bold: true}
	}
	return run{text: label, foreground: tokens.OnColor(kind), background: tokens.Color(kind), bold: true}
}

// connectionStatusColor maps a channel's connection state onto the semantic
// token that should announce it.
func connectionStatusColor(status ConnectionStatus, tokens theme.Tokens) string {
	switch status {
	case ConnectionConnected:
		return tokens.Success
	case ConnectionConnecting, ConnectionReconnecting:
		return tokens.Warning
	case ConnectionDisconnected, ConnectionFailed:
		return tokens.Error
	default:
		return tokens.Muted
	}
}

// visibleChatRows returns exactly the styled rows the chat pane will draw,
// styling only the window rather than the whole backlog. It is equivalent to
// visibleRows(chatRows(layout), height, scrollOffset) but does not pay to
// style rows that are scrolled off screen.
func (m shellModel) visibleChatRows(layout shellLayout) []string {
	height := layout.chatContentHeight
	if height <= 0 {
		return nil
	}
	active := m.activeChannelState()
	rowWidth := m.chatRowWidth(layout)
	if m.channels.empty() {
		return visibleRows(m.noChannelRows(rowWidth), height, active.scrollOffset)
	}

	blocks := m.visibleChatRowBlocks(layout)
	total := chatRowBlockCount(blocks)
	if total == 0 && active.messageFilters.active() {
		return []string{backgroundStyledLine(m.emptyFilterRow(rowWidth), m.theme.Background)}
	}
	if total <= height {
		return m.styleChatRowWindow(blocks, rowWidth, 0, -1)
	}

	// Mirrors visibleRows: scrollOffset counts rows hidden below the
	// viewport, so the window ends that far from the bottom.
	start := chatWindowStart(total, height, active.scrollOffset)
	return m.styleChatRowWindow(blocks, rowWidth, start, height)
}

// chatWindowStart returns the first row of the scroll window - the same
// window visibleChatRows styles and messageAtVisibleChatRow hit-tests -
// given the total row count, the height of the visible area, and how many
// rows are scrolled off the bottom. Both callers share it so the renderer
// and the mouse hit-tester cannot drift apart.
func chatWindowStart(total, height, scrollOffset int) int {
	if total <= height {
		return 0
	}
	offset := min(clampMin(scrollOffset, 0), total-height)
	return clampMin(total-offset-height, 0)
}

func (m shellModel) chatView(layout shellLayout) string {
	rows := m.visibleChatRows(layout)

	if len(rows) < layout.chatContentHeight {
		for len(rows) < layout.chatContentHeight {
			rows = append(rows, "")
		}
	}

	content := strings.Join(rows, "\n")
	if !layout.chatFramed {
		return fitBlock(content, layout.chatWidth, layout.chatHeight)
	}

	title := "Chat · #" + m.activeChannelName() + " · " + m.activeChatterLabel()
	if m.channels.empty() {
		title = "Chat"
	}
	return m.renderPane(paneSpec{
		icon:          "💬",
		title:         title,
		content:       content,
		width:         layout.chatWidth,
		contentHeight: layout.chatContentHeight,
		padding:       1,
		accent:        m.theme.Accent,
		focused:       m.focus == focusChat && !m.anyOverlayOpen(),
	})
}

// noChannelRows renders the empty state shown when nothing is open, which is
// where `twi chat` lands without --channel/--channels. It names the two ways
// out rather than leaving a blank pane.
//
// The headline and the scanner run on the shared frame clock so an idle pane
// still reads as a live app. Both degrade to their static frame under
// animation=off, leaving the wording and layout untouched.
func (m shellModel) noChannelRows(width int) []string {
	width = clampMin(width, 1)
	elapsed := m.frameElapsed()
	rows := []string{
		m.emptyStateLine("", width),
		m.emptyStateHeadline(noChannelHeadline, width, elapsed),
		m.emptyStateLine("", width),
		m.emptyStateLine("/channels or "+channelPickerKeyHint+" to open one", width),
		m.emptyStateLine("ctrl+p for the command palette", width),
	}
	if scanner := m.emptyStateScanner(width, elapsed); scanner != "" {
		rows = append(rows, m.emptyStateLine("", width), scanner)
	}
	return rows
}

func (m shellModel) emptyStateLine(text string, width int) string {
	return lipgloss.NewStyle().
		Foreground(lipgloss.Color(m.theme.Muted)).
		Background(lipgloss.Color(m.theme.Surface)).
		Render(fitLine(emptyStateIndent+text, width))
}

// emptyStateHeadline drifts an accent gradient through the headline. Muted is
// the near end so the resting color stays the empty state's own muted tone
// instead of turning the pane into an accent banner.
func (m shellModel) emptyStateHeadline(text string, width int, elapsed time.Duration) string {
	cfg := m.textEffectConfig(animation.EffectGradientWave)
	cfg.Base = m.theme.Muted
	cfg.Accent = m.theme.Accent
	cfg.Bold = true
	frame := animatedText(revealDisplayCells(emptyStateIndent+text, width), cfg, elapsed, m.theme.Surface)
	return paddedEffectLine(frame, width, m.theme.Surface)
}

// emptyStateScanner bounces a marker across the pane as an idle indicator:
// nothing is arriving, but the app is still ticking. The track is narrow so
// the motion stays in the corner of the eye rather than crossing the pane.
//
// The row is dropped entirely rather than frozen when animation is off: a
// stationary marker carries no meaning, unlike the headline, whose wording
// still has to be there.
func (m shellModel) emptyStateScanner(width int, elapsed time.Duration) string {
	indentWidth := uniseg.StringWidth(emptyStateIndent)
	track := min(width-indentWidth-2, emptyStateScannerWidth)
	if track < 4 || m.animationMode == string(animation.ModeOff) {
		return ""
	}
	cfg := m.textEffectConfig(animation.EffectBounce)
	cfg.Base = m.theme.Accent
	cfg.Trail = m.theme.Muted
	cfg.Width = track
	indent := backgroundSpaces(indentWidth, m.theme.Surface)
	frame := indent + animatedText(emptyStateScannerGlyph, cfg, elapsed, m.theme.Surface)
	return paddedEffectLine(frame, width, m.theme.Surface)
}

// activeChatterLabel renders the live count of chatters twi considers active
// in the current channel. It lives in the chat pane title so it is visible on
// every frame rather than being dropped by the status bar's width budget.
//
// The count is best-effort by construction (see chatterRoster): with
// membership it is JOIN/PART presence, without it, recent speakers. The "~"
// marks the second case so a small number does not read as an authoritative
// viewer count.
func (m shellModel) activeChatterLabel() string {
	state := m.activeChannelState()
	if state == nil {
		return "👥 0"
	}
	count := 0
	membershipSeen := false
	if state.roster != nil {
		count = state.roster.activeCount(m.metricsNow())
		membershipSeen = state.roster.membershipSeen
	}
	if membershipSeen {
		return fmt.Sprintf("👥 %d", count)
	}
	return fmt.Sprintf("👥 ~%d", count)
}

func (m shellModel) sidebarView(layout shellLayout) string {
	if layout.sidebarWidth <= 0 {
		return ""
	}
	contentWidth := clampMin(layout.sidebarWidth-2, 1)
	focused := m.focus == focusSidebar && !m.anyOverlayOpen()
	selected := m.panes.sidebarSelected
	lines := make([]string, 0, layout.sidebarContentHeight)
	for index, key := range m.channels.order {
		state := m.channels.states[key]
		if state == nil {
			continue
		}
		// The close affordance is only drawn on the highlighted row while
		// the sidebar has focus, so it reads as "x closes this" rather than
		// as decoration on every channel.
		showClose := focused && index == selected
		lines = append(lines, m.sidebarChannelLine(state, key == m.channels.active, contentWidth, showClose))
	}
	if len(m.channels.order) == 0 {
		lines = append(lines, fitLine(" (none open)", contentWidth))
	}
	for len(lines) < layout.sidebarContentHeight {
		lines = append(lines, fitLine("", contentWidth))
	}
	if len(lines) > layout.sidebarContentHeight {
		lines = lines[:layout.sidebarContentHeight]
	}

	return m.renderPane(paneSpec{
		icon:          "📡",
		title:         fmt.Sprintf("Channels · %02d", len(m.channels.channelNames())),
		content:       strings.Join(lines, "\n"),
		width:         layout.sidebarWidth,
		contentHeight: layout.sidebarContentHeight,
		accent:        m.theme.Success,
		focused:       focused,
	})
}

// activityLogView renders the right-hand activity log column: raids,
// subs/resubs/gift subs (from IRC, via recordActivityFromMessage), and new
// followers (from polling and diffing Get Channel Followers, via
// applyNewFollowerActivity) - most recent entries at the bottom, matching
// chat's own bottom-anchored scroll convention.
func (m shellModel) activityLogView(layout shellLayout) string {
	if layout.activityWidth <= 0 {
		return ""
	}
	contentWidth := clampMin(layout.activityWidth-2, 1)
	lines := make([]string, 0, layout.activityContentHeight)

	maxRows := clampMin(layout.activityContentHeight, 0)
	entries := m.activity.activityLog
	if len(entries) > maxRows {
		entries = entries[len(entries)-maxRows:]
	}
	for _, entry := range entries {
		lines = append(lines, m.activityLogLine(entry, contentWidth))
	}
	for len(lines) < layout.activityContentHeight {
		lines = append(lines, fitLine("", contentWidth))
	}
	if len(lines) > layout.activityContentHeight {
		lines = lines[:layout.activityContentHeight]
	}

	return m.renderPane(paneSpec{
		icon:          "⚡",
		title:         fmt.Sprintf("Activity · %02d", len(m.activity.activityLog)),
		content:       strings.Join(lines, "\n"),
		width:         layout.activityWidth,
		contentHeight: layout.activityContentHeight,
		accent:        m.theme.Warning,
	})
}

// activityLogLine renders one activity row as "HH:MM ◆ text", where the
// glyph and its color identify the event kind. The pane is narrow, so the
// timestamp is dropped before the glyph and the glyph before the text as
// width shrinks - the text is the part that always survives.
func (m shellModel) activityLogLine(entry activityEntry, width int) string {
	if width <= 0 {
		return ""
	}
	glyph, color := activityKindGlyph(entry.Kind, m.theme)
	text := entry.Text
	// The channel prefix only disambiguates when more than one channel is
	// joined; with a single channel it just eats width in a narrow pane.
	if entry.Channel != "" && len(m.channels.channelNames()) > 1 {
		text = "#" + entry.Channel + " " + text
	}

	var builder strings.Builder
	used := 0
	write := func(value, foreground string, bold bool) {
		value = fitLine(value, min(uniseg.StringWidth(value), clampMin(width-used, 0)))
		if value == "" {
			return
		}
		builder.WriteString(paneStyledText(value, foreground, m.theme.Surface, bold))
		used += uniseg.StringWidth(value)
	}

	if width >= 18 && !entry.At.IsZero() {
		write(" "+entry.At.Local().Format("15:04"), m.theme.Muted, false)
	}
	if width >= 12 {
		write(" "+glyph, color, true)
	}
	write(" "+text, m.theme.Foreground, false)
	if used < width {
		builder.WriteString(paneStyledText(strings.Repeat(" ", width-used), m.theme.Muted, m.theme.Surface, false))
	}
	return builder.String()
}

func activityKindGlyph(kind activityKind, palette theme.Palette) (string, string) {
	switch kind {
	case activityFollow:
		return "♥", palette.Success
	case activityIRCEvent:
		return "★", palette.Accent
	case activityClip:
		return "✂", palette.Warning
	case activityCheer:
		return "◈", palette.Warning
	case activityStreamStatus:
		return "●", palette.Success
	case activityMembership:
		return "⇄", palette.Muted
	default:
		return "·", palette.Muted
	}
}

func channelStatusIndicator(status ConnectionStatus) string {
	switch status {
	case ConnectionConnected:
		return "*"
	case ConnectionConnecting, ConnectionReconnecting:
		return "~"
	case ConnectionFailed, ConnectionDisconnected, ConnectionClosed:
		return "!"
	default:
		return "-"
	}
}

// channelStatusColor pairs channelStatusIndicator's glyph with the color that
// makes a channel's connection state readable at a glance in the sidebar:
// green once connected, amber while that is still being negotiated, red once
// it has failed outright.
func channelStatusColor(status ConnectionStatus, palette theme.Palette) string {
	switch status {
	case ConnectionConnected:
		return palette.Success
	case ConnectionConnecting, ConnectionReconnecting:
		return palette.Warning
	case ConnectionFailed, ConnectionDisconnected, ConnectionClosed:
		return palette.Error
	default:
		return palette.Muted
	}
}

// sidebarChannelLine renders one channel row: a marker for the active
// channel, a status glyph colored by connection state, the channel name, and
// trailing unread/filter flags - then, on the highlighted row while the
// sidebar has focus, the close affordance. Segments are styled individually
// with an explicit Surface background (matching activityLogLine's own
// reasoning): renderPane wraps the joined content in one outer Background()
// call, which in lipgloss v1.1.0 only colors text up to its first embedded
// reset, so every segment after the glyph would otherwise fall through to
// the terminal's own default background.
func (m shellModel) sidebarChannelLine(state *channelState, active bool, contentWidth int, showClose bool) string {
	marker := " "
	if active {
		marker = ">"
	}
	status := channelStatusIndicator(state.status.Status)
	statusColor := channelStatusColor(state.status.Status, m.theme)
	suffix := ""
	if state.unread > 0 {
		suffix += fmt.Sprintf(" %d", state.unread)
	}
	if state.messageFilters.active() {
		suffix += " f"
	}

	budget := contentWidth
	if showClose {
		budget = clampMin(contentWidth-uniseg.StringWidth(sidebarCloseAffordance), 0)
	}

	var b strings.Builder
	used := 0
	write := func(value, foreground string, bold bool) {
		value = fitLine(value, min(uniseg.StringWidth(value), clampMin(budget-used, 0)))
		if value == "" {
			return
		}
		b.WriteString(paneStyledText(value, foreground, m.theme.Surface, bold))
		used += uniseg.StringWidth(value)
	}

	write(marker, m.theme.Foreground, false)
	write(" "+status, statusColor, true)
	write(" #"+state.name, m.theme.Foreground, false)
	write(suffix, m.theme.Muted, false)

	if showClose {
		b.WriteString(paneStyledText(sidebarCloseAffordance, m.theme.Muted, m.theme.Surface, false))
	}
	return b.String()
}

// chatRowCount reports how many rows chatRows would produce, without paying
// for the string styling of every row. Scroll clamping needs only the count,
// and it runs from several Update paths per arriving message.
func (m shellModel) chatRowCount(layout shellLayout) int {
	if m.channels.empty() {
		return len(m.noChannelRows(m.chatRowWidth(layout)))
	}
	blocks := m.visibleChatRowBlocks(layout)
	count := chatRowBlockCount(blocks)
	if count == 0 && m.activeChannelState().messageFilters.active() {
		return 1
	}
	return count
}

func (m shellModel) visibleChatRowBlocks(layout shellLayout) []chatRowBlock {
	active := m.activeChannelState()
	rowWidth := m.chatMessageContentWidth(layout)

	blocks := active.visibleMessageBlocks(m.mentionLogin)
	assignChatAuthorGroups(blocks)
	// Rendering happens after grouping because LayoutGrouped needs to know
	// whether a message continues the previous author's block. Reveal frames
	// are already-rendered partial rows, so they are left as-is.
	params := m.chatRenderParams(rowWidth)
	for index := range blocks {
		if blocks[index].revealed {
			continue
		}
		message := blocks[index].message
		continuesGroup := blocks[index].continuesGroup
		meta := m.authorMeta(message)
		blocks[index].rows = m.rowCache.rows(message, continuesGroup, meta, params, func() []render.Row {
			opts := m.renderOptions(rowWidth)
			opts.ContinuesGroup = continuesGroup
			opts.Meta = meta
			return render.Rows(message, opts)
		})
	}
	return blocks
}

// chatRenderParams mirrors the non-message inputs of renderOptions so the row
// cache can detect a change that invalidates every cached message.
func (m shellModel) chatRenderParams(width int) chatRenderParams {
	opts := m.renderOptions(width)
	return chatRenderParams{
		width:        opts.Width,
		layout:       opts.Layout,
		badges:       opts.Badges,
		highlight:    opts.HighlightEmotes,
		fullUsername: opts.FullUsername,
		showAvatars:  opts.Assets.ShowAvatars,
		palette:      opts.Palette,
	}
}

// assignChatAuthorGroups joins adjacent visible messages from the same author
// into one visual group. Filters are applied before this pass, so grouping
// reflects exactly what the user can see rather than hidden history. It
// leaves groupIndex, the arrival-order number that picks the stripe, alone.
//
// This walks the whole visible backlog on every call, so it compares
// identities directly with chatGroupIdentityEqual rather than going through
// chatAuthorGroupKey: building that key allocates a lowercased, prefixed
// string per message, which added up across a large scrollback.
func assignChatAuthorGroups(blocks []chatRowBlock) {
	var previous chatGroupIdentity
	for index := range blocks {
		identity := chatGroupIdentityOf(blocks[index].message)
		if index == 0 || !chatGroupIdentityEqual(identity, previous) {
			blocks[index].separatorBefore = index > 0
			if index > 0 {
				blocks[index-1].groupEnd = true
			}
		} else {
			blocks[index].continuesGroup = true
		}
		previous = identity
	}
	if len(blocks) > 0 {
		blocks[len(blocks)-1].groupEnd = true
	}
}

// chatGroupIdentity is the allocation-free counterpart of chatAuthorGroupKey:
// same precedence and grouping semantics, but comparable with
// chatGroupIdentityEqual instead of string equality, so assignChatAuthorGroups
// does not have to build a key string for every message it walks.
type chatGroupIdentity struct {
	kind  byte // 'a' = author identity, 'm' = message ID, 0 = anonymous
	value string
}

func chatGroupIdentityOf(message twitch.ChatMessage) chatGroupIdentity {
	for _, identity := range []string{message.AuthorLogin, message.AuthorID, message.DisplayName} {
		if identity = strings.TrimSpace(identity); identity != "" {
			return chatGroupIdentity{kind: 'a', value: identity}
		}
	}
	if messageID := strings.TrimSpace(message.ID); messageID != "" {
		return chatGroupIdentity{kind: 'm', value: messageID}
	}
	return chatGroupIdentity{}
}

// chatGroupIdentityEqual mirrors chatAuthorGroupKey equality: anonymous
// identities (blockIndex-qualified in the key form) never match, and the kind
// byte keeps the author and message-ID spaces from colliding the way the
// key's "author:"/"message:" prefixes did.
func chatGroupIdentityEqual(a, b chatGroupIdentity) bool {
	return a.kind != 0 && a.kind == b.kind && strings.EqualFold(a.value, b.value)
}

func chatAuthorGroupKey(message twitch.ChatMessage, blockIndex int) string {
	for _, identity := range []string{message.AuthorLogin, message.AuthorID, message.DisplayName} {
		if identity = strings.TrimSpace(identity); identity != "" {
			return "author:" + strings.ToLower(identity)
		}
	}
	if messageID := strings.TrimSpace(message.ID); messageID != "" {
		return "message:" + strings.ToLower(messageID)
	}
	eventID := strings.ToLower(strings.TrimSpace(message.SystemEventID))
	return fmt.Sprintf("anonymous:%s:%d", eventID, blockIndex)
}

func (m shellModel) messageVisibleForState(state *channelState, message twitch.ChatMessage) bool {
	if state == nil {
		return true
	}
	return state.messageFilters.matches(message, m.mentionLogin)
}

func chatRowBlockCount(blocks []chatRowBlock) int {
	total := 0
	for _, block := range blocks {
		if block.separatorBefore {
			total++
		}
		total += chatRowBlockRowCount(block)
	}
	return total
}

func chatRowBlockRowCount(block chatRowBlock) int {
	if len(block.rows) == 0 {
		return 1
	}
	return len(block.rows)
}

func (m shellModel) emptyFilterRow(width int) string {
	active := m.activeChannelState()
	summary := active.messageFilters.summary()
	hidden := len(active.messages) + len(active.activeOrder)
	detail := "no messages yet"
	if hidden > 0 {
		detail = fmt.Sprintf("no matching messages (%d hidden)", hidden)
	}
	return fitLine(" filter: "+summary+" - "+detail, width)
}

func (m shellModel) helpView(width, height int) string {
	lines := m.helpLines(width, height)
	if len(lines) > 0 && width >= 6 {
		lines[0] = "⌨ " + strings.TrimLeft(lines[0], " ")
	}
	tokens := m.tokens()
	styled := make([]string, len(lines))
	for i, line := range lines {
		styled[i] = renderRuns(width, tokens.Surface, helpLineRuns(line, tokens)...)
	}
	return strings.Join(styled, "\n")
}

// helpLineRuns styles one help row without changing its text: the "keys"
// half of each "keys: description" part becomes a keycap (raised fill,
// accent, bold), descriptions stay muted, and the " | " group separators
// recede to faint. Parts with no ": " (the compact fallbacks) pass through
// quietly.
func helpLineRuns(line string, tokens theme.Tokens) []run {
	var runs []run
	parts := strings.Split(line, " | ")
	for index, part := range parts {
		if index > 0 {
			runs = append(runs, separatorRun(" | ", tokens))
		}
		keys, description, found := strings.Cut(part, ": ")
		switch {
		case found:
			runs = append(runs, keycap(keys, tokens))
			runs = append(runs, run{text: ": ", foreground: tokens.Faint})
			runs = append(runs, run{text: description, foreground: tokens.Muted})
		case strings.HasPrefix(part, "⌨ "):
			runs = append(runs, run{text: "⌨ ", foreground: tokens.Accent, bold: true})
			runs = append(runs, run{text: strings.TrimPrefix(part, "⌨ "), foreground: tokens.Muted})
		default:
			runs = append(runs, run{text: part, foreground: tokens.Muted})
		}
	}
	return runs
}

func fitLine(value string, width int) string {
	if width <= 0 {
		return ""
	}

	var builder strings.Builder
	used := 0
	graphemes := uniseg.NewGraphemes(value)
	for graphemes.Next() {
		cluster := graphemes.Str()
		clusterWidth := uniseg.StringWidth(cluster)
		if used+clusterWidth > width {
			break
		}
		builder.WriteString(cluster)
		used += clusterWidth
	}
	if used < width {
		builder.WriteString(strings.Repeat(" ", width-used))
	}
	return builder.String()
}

func (m *shellModel) cycleFocus() {
	switch m.focus {
	case focusChat:
		m.focus = focusComposer
	case focusComposer:
		// The sidebar only joins the cycle while it is on screen, so tab
		// never stops on something invisible.
		if m.layout().sidebarWidth > 0 {
			m.syncSidebarSelectionToActive()
			m.focus = focusSidebar
			return
		}
		m.focus = focusChat
	default:
		m.focus = focusChat
	}
}

func messageFilterForShortcutRune(r rune) (messageFilter, bool) {
	for _, def := range messageFilterDefinitions {
		if def.shortcut == string(r) {
			return def.filter, true
		}
	}
	return 0, false
}

func (m *shellModel) toggleActiveMessageFilter(filter messageFilter) tea.Cmd {
	m.activeChannelState().messageFilters.toggle(filter)
	m.clampScroll()
	return m.asyncAssetCommand()
}

func (m *shellModel) resetActiveMessageFilters() tea.Cmd {
	state := m.activeChannelState()
	if !state.messageFilters.active() {
		return nil
	}
	state.messageFilters.reset()
	m.clampScroll()
	return m.asyncAssetCommand()
}

func (m *shellModel) scrollBy(delta int) {
	if delta == 0 {
		return
	}
	m.activeChannelState().scrollOffset += delta
	m.clampScroll()
}

func (m *shellModel) clampScroll() {
	active := m.activeChannelState()
	if active.scrollOffset <= 0 {
		// maxScrollOffset is never negative, so the live tail needs no
		// backlog row count: skipping it keeps per-message cost flat.
		active.scrollOffset = 0
		return
	}
	active.scrollOffset = min(active.scrollOffset, m.maxScrollOffset())
}

func (m shellModel) maxScrollOffset() int {
	layout := m.layout()
	visible := layout.chatContentHeight
	total := m.chatRowCount(layout)
	if visible <= 0 || total <= visible {
		return 0
	}
	return total - visible
}

func (m shellModel) renderOptions(width int) render.Options {
	opts := render.DefaultOptions(width)
	opts.Palette = m.theme
	opts.Assets = render.FallbackAssetOptions()
	opts.Assets.ShowAvatars = m.avatarMode != "off"
	opts.Layout = m.display.messageLayout
	opts.Badges = m.display.badgeMode
	opts.HighlightEmotes = m.display.highlightEmotes
	opts.FullUsername = m.display.fullUsername
	return opts
}

// messageRenderOptions returns render options for one message, adding the
// per-message context Rows cannot infer: whether it continues the previous
// author's group, and what twi knows about the author.
func (m shellModel) messageRenderOptions(width int, message twitch.ChatMessage, continuesGroup bool) render.Options {
	opts := m.renderOptions(width)
	opts.ContinuesGroup = continuesGroup
	opts.Meta = m.authorMeta(message)
	return opts
}

// continuesActiveGroup reports whether message follows another from the same
// author at the tail of the active channel, matching what
// assignChatAuthorGroups would decide once the message is on screen. Reveal
// rows are rendered before that pass runs, so grouping has to be predicted
// here or an animating message would draw a duplicate author header.
func (m shellModel) continuesActiveGroup(message twitch.ChatMessage) bool {
	state := m.activeChannelState()
	if state == nil {
		return false
	}
	var previous twitch.ChatMessage
	switch {
	case len(state.activeOrder) > 0:
		previous = state.activeMessages[state.activeOrder[len(state.activeOrder)-1]]
	case len(state.messages) > 0:
		previous = state.messages[len(state.messages)-1]
	default:
		return false
	}
	if !m.messageVisibleForState(state, previous) {
		return false
	}
	// The block indices only matter for anonymous messages, which never
	// group; any distinct pair of indices gives the same answer here.
	return chatAuthorGroupKey(previous, 0) == chatAuthorGroupKey(message, 1)
}

// authorMeta resolves roster context for a message's author. An author twi
// has never recorded yields an AuthorMeta with no claims - Now is still set,
// since render.timestampText needs it for every message's relative/absolute
// timestamp decision, not just ones with roster context to show.
func (m shellModel) authorMeta(message twitch.ChatMessage) render.AuthorMeta {
	// Truncated to the minute because render.humanizeDuration is
	// minute-granular at its finest: a raw clock would produce identical
	// output while changing on every frame, which defeats row caching for
	// every message twi renders.
	now := m.metricsNow().Truncate(time.Minute)
	state := m.activeChannelState()
	if state == nil {
		return render.AuthorMeta{Now: now}
	}
	login := message.AuthorLogin
	if strings.TrimSpace(login) == "" {
		login = message.DisplayName
	}
	entry, ok := state.roster.lookup(login)
	if !ok {
		return render.AuthorMeta{Now: now}
	}
	return render.AuthorMeta{
		Role:             entry.roleLabel(),
		SubscribedMonths: entry.SubscribedMonths,
		FollowsSince:     entry.FollowsSince,
		FollowKnown:      entry.FollowKnown,
		FirstSeen:        entry.FirstSeen,
		Now:              now,
	}
}

// insertComposerText appends typed or pasted text to the composer.
//
// A bracketed paste arrives as one burst of runes and can carry line breaks
// and more text than Twitch will accept. The transport already refuses to put
// a line break on the wire, but silently sending only part of what the
// composer shows is its own surprise, so both are resolved here where the
// user can still see and edit the result: breaks collapse to spaces, and the
// text stops at Twitch's limit rather than being trimmed later.
func (m *shellModel) insertComposerText(text string) {
	state := m.activeChannelState()
	if state.appendDraft(text) {
		state.sendFeedback = draftCappedFeedback
	}
}

func (m *shellModel) selectReplyMessage(delta int) {
	messages := m.replyableMessages()
	if len(messages) == 0 {
		return
	}

	index := -1
	state := m.activeChannelState()
	currentID := replyMessageID(state.replyTo)
	for i, message := range messages {
		if message.ID == currentID {
			index = i
			break
		}
	}
	if index == -1 {
		if delta < 0 {
			index = len(messages) - 1
		} else {
			index = 0
		}
	} else {
		index += delta
		if index < 0 {
			index = 0
		}
		if index >= len(messages) {
			index = len(messages) - 1
		}
	}

	state.replyTo = replyContextFromMessage(messages[index])
}

func (m *shellModel) startReplyMode() {
	state := m.activeChannelState()
	if state.replyTo == nil {
		m.selectReplyMessage(-1)
	}
	if state.replyTo != nil {
		m.focus = focusComposer
	}
}

func (m shellModel) replyableMessages() []twitch.ChatMessage {
	active := m.activeChannelState()
	messages := make([]twitch.ChatMessage, 0, len(active.messages)+len(active.activeOrder))
	for _, message := range active.messages {
		if strings.TrimSpace(message.ID) != "" && m.messageVisibleForState(active, message) {
			messages = append(messages, message)
		}
	}
	for _, id := range active.activeOrder {
		message, ok := active.activeMessages[id]
		if !ok || strings.TrimSpace(message.ID) == "" || !m.messageVisibleForState(active, message) {
			continue
		}
		messages = append(messages, message)
	}
	return messages
}

func replyContextFromMessage(message twitch.ChatMessage) *composerReplyContext {
	author := displayReplyAuthor(message)
	text := compactReplyText(message.Text)
	if text == "" && len(message.Fragments) > 0 {
		var builder strings.Builder
		for _, fragment := range message.Fragments {
			builder.WriteString(fragment.Text)
		}
		text = compactReplyText(builder.String())
	}
	return &composerReplyContext{
		MessageID: message.ID,
		Author:    author,
		Text:      text,
	}
}

func displayReplyAuthor(message twitch.ChatMessage) string {
	if message.DisplayName != "" {
		return message.DisplayName
	}
	if message.AuthorLogin != "" {
		return message.AuthorLogin
	}
	return "unknown"
}

func compactReplyText(text string) string {
	return strings.Join(strings.Fields(text), " ")
}

func (m shellModel) replyContextLine(width int) string {
	reply := m.activeChannelState().replyTo
	if reply == nil {
		return ""
	}
	line := " Replying to " + redactDiagnosticText(replyAuthor(reply))
	if reply.Text != "" {
		line += ": " + redactDiagnosticText(reply.Text)
	}
	return fitLine(line, clampMin(width, 1))
}

func (m shellModel) focusName() string {
	if m.palette.open {
		return "palette"
	}
	if m.focus == focusComposer {
		return "composer"
	}
	if m.focus == focusSidebar {
		return "channels"
	}
	return "chat"
}

func (m shellModel) helpLines(width, height int) []string {
	source := m.sourceDetail
	if source == "" {
		source = "chat source"
	}
	if !m.helpExpanded {
		if width < 20 {
			return []string{" ^p | tab"}
		}
		if width < 38 {
			return []string{" ctrl+p palette | tab focus"}
		}
		line := compactHelpLine()
		if width >= 112 {
			line += " | " + source
		}
		return []string{line}
	}

	// Below 38 columns there is no room for the generated groups, so the help
	// falls back to a hand-picked set of the five keys that matter most on a
	// very narrow terminal. This is a deliberate editorial choice rather than
	// a projection of the keymap, which is why it is written out; checking the
	// width first keeps it from looking like the generated lines are being
	// discarded.
	if width < 38 {
		return []string{
			" ctrl+p: commands",
			" i/esc | tab | jk",
			" ?: help | ctrl+c: quit",
		}
	}

	// The wide help is generated from keyBindings so it cannot drift from the
	// keymap. The three surfaces that document keys used to be three
	// hand-maintained lists, and ctrl+e had already fallen out of all of them.
	lines := []string{
		helpGroupLine(keyGroupChat),
		helpGroupLine(keyGroupChannels),
		helpGroupLine(keyGroupView),
		helpGroupLine(keyGroupSession) + " | " + source,
		// Display toggles go last: when a short terminal truncates the help,
		// the navigation keys are the ones that must survive.
		helpGroupLine(keyGroupDisplay),
	}
	if len(lines) > height {
		return lines[:height]
	}
	return lines
}

// visibleRows returns the height-row window of rows ending scrollOffset rows
// above the bottom. The window math is chatWindowStart's, shared so the
// renderer and the mouse hit-tester cannot drift apart.
func visibleRows(rows []string, height, scrollOffset int) []string {
	if height <= 0 || len(rows) == 0 {
		return nil
	}
	if len(rows) <= height {
		return rows
	}

	start := chatWindowStart(len(rows), height, scrollOffset)
	return rows[start : start+height]
}

func fitBlock(value string, width, height int) string {
	if height <= 0 {
		return ""
	}
	lines := strings.Split(value, "\n")
	out := padPaneLines(lines, width, height)
	return strings.Join(out, "\n")
}
