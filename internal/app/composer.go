package app

import (
	"time"

	"github.com/worxbend/twi/internal/app/chrome"
	"github.com/worxbend/twi/internal/app/widget"
	"github.com/worxbend/twi/internal/livechat"
	"github.com/worxbend/twi/internal/termtext"
)

// composerMetadataSeparator parts the channel and send state in the
// composer card's bottom border.
const composerMetadataSeparator = " · "

// composerView renders the composer as a rounded input card
// (chrome.ComposerCard) whose frame lights up and whose left edge turns
// heavy while it has the keys, so focus reads without color. See
// composerCardContent for what the rows and the bottom border show. A card
// without its top border is the compact form; the narrowest get plain text.
func composerView(m shellModel, layout shellLayout) string {
	if layout.composerHeight <= 0 {
		return ""
	}
	if !layout.composerFramed {
		return plainComposerView(m, layout)
	}
	card := chrome.ComposerCard{
		Width: layout.width, Top: layout.composerHeight >= composerCardHeight, Focused: composerFocused(m),
		Frame: m.theme.Border, Canvas: canvasBackground(m), Surface: m.theme.Surface,
	}
	if card.Focused {
		card.Frame = m.theme.focus.colors[gradientPhase(m, focusGradientSteps)]
	}
	inner := layout.composerHeight - 1
	if card.Top {
		inner--
	}
	card.Rows, card.Footer = composerCardContent(m, inner, layout.width)
	return chrome.RenderComposerCard(card)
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

// composerCardContent fills a card width cells wide that has inner rows:
// the reply chip above the draft when there is a row for it, and the bottom
// border, which takes the @mention chips first, then a reply chip with no
// row of its own, then the channel and send state.
func composerCardContent(m shellModel, inner, width int) (rows [][]widget.Run, footer []widget.Run) {
	reply := activeChannelState(m).composer.replyTo
	if reply != nil && inner >= 2 {
		rows = append(rows, composerReplyChip(m, reply, chrome.CardContentWidth(width)))
		reply = nil
	}
	for len(rows) < inner-1 {
		rows = append(rows, nil)
	}
	rows = append(rows, composerInputSegments(m, chrome.CardContentWidth(width)))
	if matches := mentionSuggestions(m); len(matches) > 0 {
		return rows, widget.MentionChips(matches, mentionSelectedIndex(m, matches), chrome.CardFooterRoom(width), tokens(m), m.theme.focus.pillFG)
	}
	if reply != nil {
		return rows, composerReplyChip(m, reply, chrome.CardFooterRoom(width))
	}
	return rows, composerMetadataSegments(m)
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
		foreground = tokens(m).MutedText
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

func composerReplyChip(m shellModel, reply *composerReplyContext, room int) []widget.Run {
	author := widget.RedactDiagnosticText(replyAuthor(reply))
	return chrome.ReplyChip(author, widget.RedactDiagnosticText(compactReplyText(reply.Text)), room, tokens(m))
}

func composerMetadataSegments(m shellModel) []widget.Run {
	state, color := composerStateLabel(m)
	return []widget.Run{
		{Text: composerChannelLabel(m), Foreground: tokens(m).Text, Bold: true},
		{Text: composerMetadataSeparator, Foreground: tokens(m).Faint},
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
	tok := tokens(m)
	switch activeChannelState(m).sending.state {
	case composerSendQueued:
		return "queued", tok.WarningText
	case composerSendSending:
		return "sending", tok.WarningText
	case composerSendSucceeded:
		return "sent", tok.SuccessText
	case composerSendFailed:
		return "failed", tok.ErrorText
	case composerSendRateLimited:
		return "rate limited", tok.ErrorText
	default:
		return "ready", tok.SuccessText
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
