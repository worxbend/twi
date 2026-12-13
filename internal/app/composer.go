package app

import (
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/worxbend/twi/internal/app/widget"
	"github.com/worxbend/twi/internal/livechat"
	"github.com/worxbend/twi/internal/termtext"
)

// composerMetadataSeparator parts the segments of the composer footer and
// the reply preview above it.
const composerMetadataSeparator = " · "

// composerView renders an OpenCode-inspired input surface: a quiet inset
// panel, one focus rail, a block cursor, and a compact metadata footer. The
// borderless shape keeps the chat hierarchy light while send/reply state stays
// visible. Small terminals collapse to a compact surface or plain text.
func composerView(m shellModel, layout shellLayout) string {
	if layout.composerHeight <= 0 {
		return ""
	}
	if !layout.composerFramed {
		return plainComposerView(m, layout)
	}

	panelHeight := layout.composerHeight
	panelWidth := max(layout.width-2, 1)
	bodyWidth := max(panelWidth-1, 0)
	bodyPadding := 1
	if bodyWidth >= 12 {
		bodyPadding = 2
	}
	contentWidth := max(bodyWidth-bodyPadding*2, 0)

	lines := make([]string, 0, layout.composerHeight)
	panelLines := composerPanelLines(m, panelHeight, contentWidth)
	// Focus is a glyph, not only a colour: ▌ while this composer has the
	// keystrokes, │ while it does not. A monochrome terminal still shows which
	// surface will take the next key. The colour still follows the pane rail.
	focused := composerFocused(m)
	railGlyph := "│"
	railColor := m.theme.Border
	if focused {
		railGlyph = "▌"
		railColor = m.theme.focus.colors[gradientPhase(m, focusGradientSteps)]
	}
	rail := lipgloss.NewStyle().
		Foreground(lipgloss.Color(railColor)).
		Background(lipgloss.Color(m.theme.Surface)).
		Bold(focused).
		Render(railGlyph)
	surfaceSpace := lipgloss.NewStyle().Background(lipgloss.Color(m.theme.Surface))
	leftPad := surfaceSpace.Render(strings.Repeat(" ", bodyPadding))
	canvasBg := canvasBackground(m)
	outerLeft := widget.BackgroundSpaces(1, canvasBg)
	for _, runs := range panelLines {
		body, used := widget.RenderRunsUnpadded(contentWidth, m.theme.Surface, runs...)
		if widget.RunsNeedLipglossWidth(runs) {
			used = lipgloss.Width(body)
		}
		bodyCells := bodyPadding + used
		var trail string
		if pad := bodyWidth - bodyCells; pad > 0 {
			trail = surfaceSpace.Render(strings.Repeat(" ", pad))
			bodyCells = bodyWidth
		}
		outerRight := ""
		if rem := layout.width - (2 + bodyCells); rem == 1 {
			outerRight = outerLeft
		} else if rem > 0 {
			outerRight = widget.BackgroundSpaces(rem, canvasBg)
		}
		lines = append(lines, outerLeft+rail+leftPad+body+trail+outerRight)
	}

	return strings.Join(lines, "\n")
}

func plainComposerView(m shellModel, layout shellLayout) string {
	active := activeChannelState(m)
	input := active.composer.text
	if input == "" && !composerFocused(m) {
		input = composerPlaceholder(m, "")
	} else if composerFocused(m) {
		cursorWidth := 0
		if layout.width >= 2 {
			cursorWidth = 1
		}
		input = termtext.TakeTail(input, max(layout.width-cursorWidth, 0))
		if cursorWidth > 0 {
			cursor := "█"
			if !composerCursorVisible(m) {
				cursor = " "
			}
			input += cursor
		}
	}
	if active.composer.replyTo != nil && layout.composerHeight >= 2 {
		input = replyContextLine(m, layout.width) + "\n" + input
	}
	return fitBlock(input, layout.width, layout.composerHeight)
}

func composerPanelLines(m shellModel, height, width int) [][]widget.Run {
	if height <= 0 {
		return nil
	}
	lines := make([][]widget.Run, 0, height)
	if activeChannelState(m).composer.replyTo != nil && height >= 3 {
		lines = append(lines, composerReplySegments(m))
	}
	// The @mention strip sits directly above the draft so the candidate list
	// is adjacent to the word being completed. It is skipped rather than
	// truncated when the composer is too short to hold it without evicting
	// the input row itself.
	if mentions := composerMentionSegments(m, mentionSuggestions(m)); len(mentions) > 0 && height >= len(lines)+3 {
		lines = append(lines, mentions)
	}
	lines = append(lines, composerInputSegments(m, width))
	for len(lines) < height-1 {
		lines = append(lines, nil)
	}
	if len(lines) < height {
		lines = append(lines, composerMetadataSegments(m))
	}
	if len(lines) > height {
		lines = lines[:height]
	}
	return lines
}

func composerInputSegments(m shellModel, width int) []widget.Run {
	focused := composerFocused(m)
	cursorWidth := 0
	if focused && width > 0 {
		cursorWidth = 1
	}
	available := max(width-cursorWidth, 0)
	input := activeChannelState(m).composer.text
	placeholder := false
	if input == "" && !focused {
		input = composerPlaceholder(m, "…")
		placeholder = true
	}
	// The composer is append-only: a focused draft wider than the surface
	// shows its tail, where the caret is.
	if focused {
		input = termtext.TakeTail(input, available)
	} else {
		input = termtext.Take(input, available)
	}
	foreground := m.theme.Foreground
	if placeholder {
		foreground = m.theme.Muted
	}
	segments := []widget.Run{{Text: input, Foreground: foreground}}
	if focused && width > 0 {
		cursor := "█"
		if !composerCursorVisible(m) {
			cursor = " "
		}
		segments = append(segments, widget.Run{Text: cursor, Foreground: m.theme.Foreground, Bold: true})
	}
	return segments
}

func composerReplySegments(m shellModel) []widget.Run {
	reply := activeChannelState(m).composer.replyTo
	if reply == nil {
		return nil
	}
	author := widget.RedactDiagnosticText(replyAuthor(reply))
	segments := []widget.Run{
		{Text: "↳ Replying to", Foreground: m.theme.Accent, Bold: true},
		{Text: " " + author, Foreground: m.theme.Foreground},
	}
	if reply.Text != "" {
		segments = append(segments,
			widget.Run{Text: composerMetadataSeparator, Foreground: m.theme.Muted},
			widget.Run{Text: widget.RedactDiagnosticText(compactReplyText(reply.Text)), Foreground: m.theme.Muted, Italic: true},
		)
	}
	return segments
}

func composerMetadataSegments(m shellModel) []widget.Run {
	state, color := composerStateLabel(m)
	return []widget.Run{
		{Text: "✉ Chat", Foreground: m.theme.Accent, Bold: true},
		{Text: composerMetadataSeparator, Foreground: m.theme.Muted},
		{Text: composerChannelLabel(m), Foreground: m.theme.Foreground, Bold: true},
		{Text: composerMetadataSeparator, Foreground: m.theme.Muted},
		{Text: state, Foreground: color, Bold: state != "ready"},
	}
}

// composerPlaceholder names what typing will do. With nothing open the
// composer is still usable - /channels is typed into it - so the prompt
// points there instead of naming a channel that does not exist.
func composerPlaceholder(m shellModel, suffix string) string {
	if m.channels.empty() {
		return "/channels to open a channel" + suffix
	}
	// A source that cannot send replays history, except the --mock stand-in.
	switch m.services.client.(type) {
	case nil, *mockChatSource, livechat.Sender:
		return "Message #" + activeChannelName(m) + suffix
	}
	return "Read-only history #" + activeChannelName(m) + suffix
}

func composerChannelLabel(m shellModel) string {
	if m.channels.empty() {
		return "no channel"
	}
	return "#" + activeChannelName(m)
}

func composerStateLabel(m shellModel) (string, string) {
	switch activeChannelState(m).sending.state {
	case composerSendQueued:
		return "queued", m.theme.Warning
	case composerSendSending:
		return "sending", m.theme.Warning
	case composerSendSucceeded:
		return "sent", m.theme.Success
	case composerSendFailed:
		return "failed", m.theme.Error
	case composerSendRateLimited:
		return "rate limited", m.theme.Error
	default:
		return "ready", m.theme.Success
	}
}

func composerFocused(m shellModel) bool {
	return m.focus == focusComposer && !anyOverlayOpen(m)
}

func composerCursorVisible(m shellModel) bool {
	if !composerFocused(m) {
		return false
	}
	if m.motion.off() || m.frames.lastFrameAt.IsZero() {
		return true
	}
	interval := 500 * time.Millisecond
	if m.motion.reduced() {
		interval = time.Second
	}
	return (m.frames.lastFrameAt.UnixNano()/int64(interval))%2 == 0
}
