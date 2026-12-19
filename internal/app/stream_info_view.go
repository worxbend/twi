package app

import (
	"strings"

	"github.com/worxbend/twi/internal/app/chrome"
	"github.com/worxbend/twi/internal/app/widget"
	"github.com/worxbend/twi/internal/broadcast"
	"github.com/worxbend/twi/internal/termtext"
)

func bodyFormContentWidth(layout shellLayout) int {
	if layout.body.framed {
		return max(layout.width-4, 1)
	}
	return layout.width
}

func renderBodyFormPane(m shellModel, layout shellLayout, icon chrome.PaneKind, title string, lines []widget.FormLine) string {
	content := strings.Join(widget.StyleFormLines(tokens(m), lines, bodyFormContentWidth(layout)), "\n")
	if !layout.body.framed {
		return fitBlock(content, layout.width, layout.body.height)
	}
	return renderPane(m, chrome.PaneSpec{
		Icon:          chrome.PaneIcon(icon),
		Title:         title,
		Content:       content,
		Width:         layout.width,
		ContentHeight: layout.body.contentHeight,
		Padding:       1,
		Accent:        m.frameAccent(),
		Focused:       true,
	})
}

func streamInfoView(m shellModel, layout shellLayout) string {
	lines := streamInfoLines(m, bodyFormContentWidth(layout), layout.body.contentHeight)
	return renderBodyFormPane(m, layout, chrome.PaneStreamInfo, "Stream Info", lines)
}

// broadcastUnavailableLines is a broadcast tab without Twitch API access.
func broadcastUnavailableLines() []widget.FormLine {
	return []widget.FormLine{
		{Text: " Unavailable: requires Twitch API credentials (client ID + OAuth token).", Kind: widget.FormError},
		{Text: " Run `twi login` to grant channel:manage:broadcast, then restart twi.", Kind: widget.FormQuiet},
	}
}

// broadcastLoadFailedLines is a broadcast tab whose load failed. Twitch API
// error bodies run past one line; they are wrapped rather than cut off
// before the actionable part.
func broadcastLoadFailedLines(errText, shortcut string, width int) []widget.FormLine {
	lines := widget.FormLines(widget.FormError, termtext.WrapIndented("Load failed: "+errText, " ", width)...)
	return append(lines, widget.FormLine{Text: " Reopen the tab (" + shortcut + ") to retry.", Kind: widget.FormQuiet})
}

func streamInfoLines(m shellModel, width, height int) []widget.FormLine {
	if height <= 0 {
		return nil
	}

	// The pane's title already names the tab and the help bar lists its
	// keys, so no row inside repeats either.
	var lines []widget.FormLine
	switch {
	case !m.services.broadcast.Has(broadcast.FeatureChannelInfo):
		lines = broadcastUnavailableLines()
	case m.streamInfo.load.status == asyncInFlight && !m.streamInfo.loaded:
		lines = widget.FormLines(widget.FormQuiet, " Loading current stream info...")
	case m.streamInfo.load.status == asyncFailed:
		lines = broadcastLoadFailedLines(m.streamInfo.load.err, "alt+2", width)
	default:
		lines = streamInfoFieldLines(m, width)
	}

	return widget.PadFormLines(lines, width, height)
}

// streamInfoFieldLines is the fields as a key/value table, the selected one
// marked and, while it is edited, showing the draft with a cursor; then the
// save's progress or outcome, if any, under a blank row.
func streamInfoFieldLines(m shellModel, width int) []widget.FormLine {
	fields := make([]widget.Field, streamInfoFieldCount)
	for field := range streamInfoFieldCount {
		fields[field] = widget.Field{Key: streamInfoFieldLabels[field], Value: m.streamInfo.values[field]}
	}
	if m.streamInfo.editing {
		fields[m.streamInfo.selected].Value = m.streamInfo.editor.BeforeCursor() + "█" + m.streamInfo.editor.AfterCursor()
	}
	lines := append(widget.FieldRows(fields, int(m.streamInfo.selected), width), widget.FormLine{})
	switch m.streamInfo.save.status {
	case asyncInFlight:
		return append(lines, widget.FormLine{Text: " saving...", Kind: widget.FormQuiet})
	case asyncFailed:
		return append(lines, widget.FormLines(widget.FormError, termtext.WrapIndented("save failed: "+m.streamInfo.save.err, " ", width)...)...)
	case asyncNoChange:
		return append(lines, widget.FormLine{Text: " no changes to save", Kind: widget.FormQuiet})
	case asyncSucceeded:
		return append(lines, widget.FormLine{Text: " saved", Kind: widget.FormSuccess})
	}
	return lines[:len(lines)-1]
}
