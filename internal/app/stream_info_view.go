package app

import (
	"fmt"
	"strings"

	"github.com/worxbend/twi/internal/broadcast"
	"github.com/worxbend/twi/internal/termtext"
)

// streamInfoTitleRow heads the tab's placeholder states (loading, error,
// unavailable) the same way the field list is headed when loaded.
const streamInfoTitleRow = " Stream Info"

func streamInfoView(m shellModel, layout shellLayout) string {
	contentWidth := layout.width
	if layout.body.framed {
		contentWidth = clampMin(layout.width-4, 1)
	}
	lines := streamInfoLines(m, contentWidth, layout.body.contentHeight)
	content := strings.Join(styleFormLines(tokens(m), lines, contentWidth), "\n")
	if !layout.body.framed {
		return fitBlock(content, layout.width, layout.body.height)
	}
	return renderPane(m, paneSpec{
		icon:          m.paneIcon(paneStreamInfo),
		title:         "Stream Info",
		content:       content,
		width:         layout.width,
		contentHeight: layout.body.contentHeight,
		padding:       1,
		accent:        m.frameAccent(),
		focused:       true,
	})
}

func streamInfoLines(m shellModel, width, height int) []formLine {
	if height <= 0 {
		return nil
	}

	var lines []formLine
	switch {
	case !m.services.broadcast.Has(broadcast.FeatureChannelInfo):
		lines = []formLine{
			{Text: streamInfoTitleRow, Kind: formHeader},
			{Text: " Unavailable: requires Twitch API credentials (client ID + OAuth token).", Kind: formError},
			{Text: " Run `twi login` to grant channel:manage:broadcast, then restart twi.", Kind: formQuiet},
		}
	case m.streamInfo.load.status == asyncInFlight && !m.streamInfo.loaded:
		lines = []formLine{{Text: streamInfoTitleRow, Kind: formHeader}, {Text: " Loading current stream info...", Kind: formQuiet}}
	case m.streamInfo.load.status == asyncFailed:
		// Twitch API error bodies run past one line; wrap them rather than
		// cut off the actionable part.
		lines = append(formLines(formHeader, streamInfoTitleRow), formLines(formError, termtext.WrapIndented("Load failed: "+m.streamInfo.load.err, " ", width)...)...)
		lines = append(lines, formLine{Text: " Reopen the tab (alt+2) to retry.", Kind: formQuiet})
	default:
		lines = streamInfoFieldLines(m, width)
	}

	return padFormLines(lines, width, height)
}

func streamInfoFieldLines(m shellModel, width int) []formLine {
	var lines []formLine
	switch m.streamInfo.save.status {
	case asyncInFlight:
		lines = formLines(formHeader, " Stream Info (saving...)")
	case asyncFailed:
		lines = formLines(formError, termtext.WrapIndented("Stream Info: save failed: "+m.streamInfo.save.err, " ", width)...)
	case asyncNoChange:
		lines = formLines(formHeader, " Stream Info: no changes to save")
	case asyncSucceeded:
		lines = formLines(formSuccess, " Stream Info: saved")
	default:
		lines = formLines(formHeader, " Stream Info (enter=edit/select category, ctrl+s=save, esc=dismiss)")
	}

	for field := streamInfoField(0); field < streamInfoFieldCount; field++ {
		prefix, kind := "  ", formField
		value := m.streamInfo.values[field]
		if m.streamInfo.selected == field {
			prefix, kind = pickerSelectedPrefix, formSelected
			if m.streamInfo.editing {
				value = m.streamInfo.editor.String() + "█"
			}
		}
		lines = append(lines, formLine{Text: fmt.Sprintf("%s%s: %s", prefix, streamInfoFieldLabels[field], value), Kind: kind})
	}
	return lines
}
