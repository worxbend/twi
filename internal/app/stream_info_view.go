package app

import (
	"fmt"
	"strings"

	"github.com/worxbend/twi/internal/app/widget"
	"github.com/worxbend/twi/internal/broadcast"
	"github.com/worxbend/twi/internal/termtext"
)

// streamInfoTitleRow heads the tab's placeholder states (loading, error,
// unavailable) the same way the field list is headed when loaded.
const streamInfoTitleRow = " Stream Info"

func bodyFormContentWidth(layout shellLayout) int {
	if layout.body.framed {
		return max(layout.width-4, 1)
	}
	return layout.width
}

func renderBodyFormPane(m shellModel, layout shellLayout, icon paneKind, title string, lines []widget.FormLine) string {
	content := strings.Join(widget.StyleFormLines(tokens(m), lines, bodyFormContentWidth(layout)), "\n")
	if !layout.body.framed {
		return fitBlock(content, layout.width, layout.body.height)
	}
	return renderPane(m, paneSpec{
		icon:          m.paneIcon(icon),
		title:         title,
		content:       content,
		width:         layout.width,
		contentHeight: layout.body.contentHeight,
		padding:       1,
		accent:        m.frameAccent(),
		focused:       true,
	})
}

func streamInfoView(m shellModel, layout shellLayout) string {
	lines := streamInfoLines(m, bodyFormContentWidth(layout), layout.body.contentHeight)
	return renderBodyFormPane(m, layout, paneStreamInfo, "Stream Info", lines)
}

func broadcastUnavailableLines(header string) []widget.FormLine {
	return []widget.FormLine{
		{Text: header, Kind: widget.FormHeader},
		{Text: " Unavailable: requires Twitch API credentials (client ID + OAuth token).", Kind: widget.FormError},
		{Text: " Run `twi login` to grant channel:manage:broadcast, then restart twi.", Kind: widget.FormQuiet},
	}
}

func broadcastLoadFailedLines(header, errText, shortcut string, width int) []widget.FormLine {
	// Twitch API error bodies run past one line; wrap them rather than
	// cut off the actionable part.
	lines := append(widget.FormLines(widget.FormHeader, header), widget.FormLines(widget.FormError, termtext.WrapIndented("Load failed: "+errText, " ", width)...)...)
	return append(lines, widget.FormLine{Text: " Reopen the tab (" + shortcut + ") to retry.", Kind: widget.FormQuiet})
}

func streamInfoLines(m shellModel, width, height int) []widget.FormLine {
	if height <= 0 {
		return nil
	}

	var lines []widget.FormLine
	switch {
	case !m.services.broadcast.Has(broadcast.FeatureChannelInfo):
		lines = broadcastUnavailableLines(streamInfoTitleRow)
	case m.streamInfo.load.status == asyncInFlight && !m.streamInfo.loaded:
		lines = []widget.FormLine{{Text: streamInfoTitleRow, Kind: widget.FormHeader}, {Text: " Loading current stream info...", Kind: widget.FormQuiet}}
	case m.streamInfo.load.status == asyncFailed:
		lines = broadcastLoadFailedLines(streamInfoTitleRow, m.streamInfo.load.err, "alt+2", width)
	default:
		lines = streamInfoFieldLines(m, width)
	}

	return widget.PadFormLines(lines, width, height)
}

func streamInfoFieldLines(m shellModel, width int) []widget.FormLine {
	var lines []widget.FormLine
	switch m.streamInfo.save.status {
	case asyncInFlight:
		lines = widget.FormLines(widget.FormHeader, " Stream Info (saving...)")
	case asyncFailed:
		lines = widget.FormLines(widget.FormError, termtext.WrapIndented("Stream Info: save failed: "+m.streamInfo.save.err, " ", width)...)
	case asyncNoChange:
		lines = widget.FormLines(widget.FormHeader, " Stream Info: no changes to save")
	case asyncSucceeded:
		lines = widget.FormLines(widget.FormSuccess, " Stream Info: saved")
	default:
		lines = widget.FormLines(widget.FormHeader, " Stream Info (enter=edit/select category, ctrl+s=save, esc=dismiss)")
	}

	for field := streamInfoField(0); field < streamInfoFieldCount; field++ {
		prefix, kind := "  ", widget.FormField
		value := m.streamInfo.values[field]
		if m.streamInfo.selected == field {
			prefix, kind = widget.PickerSelectedPrefix, widget.FormSelected
			if m.streamInfo.editing {
				value = m.streamInfo.editor.String() + "█"
			}
		}
		lines = append(lines, widget.FormLine{Text: fmt.Sprintf("%s%s: %s", prefix, streamInfoFieldLabels[field], value), Kind: kind})
	}
	return lines
}
