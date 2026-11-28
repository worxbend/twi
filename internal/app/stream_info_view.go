package app

import (
	"fmt"
	"strings"

	"github.com/rivo/uniseg"
)

// streamInfoTitleRow heads the tab's placeholder states (loading, error,
// unavailable) the same way the field list is headed when loaded.
const streamInfoTitleRow = " Stream Info"

// wrapIndentedText greedily word-wraps text into lines no wider than width,
// each prefixed with a leading space to match the tab's other lines. Twitch
// API error bodies and long guidance messages can easily exceed one line at
// typical terminal widths, so fitLine's single-line truncation would hide
// the actionable part of the message.
func wrapIndentedText(text string, width int) []string {
	width = clampMin(width-1, 1)
	words := strings.Fields(text)
	if len(words) == 0 {
		return []string{""}
	}
	var lines []string
	current := ""
	for _, word := range words {
		candidate := word
		if current != "" {
			candidate = current + " " + word
		}
		if current != "" && uniseg.StringWidth(candidate) > width {
			lines = append(lines, " "+current)
			current = word
			continue
		}
		current = candidate
	}
	if current != "" {
		lines = append(lines, " "+current)
	}
	return lines
}

func (m shellModel) streamInfoView(layout shellLayout) string {
	contentWidth := layout.width
	if layout.streamInfoFramed {
		contentWidth = clampMin(layout.width-4, 1)
	}
	lines := m.streamInfoLines(contentWidth, layout.streamInfoContentHeight)
	content := strings.Join(m.styleFormLines(lines, contentWidth), "\n")
	if !layout.streamInfoFramed {
		return fitBlock(content, layout.width, layout.streamInfoHeight)
	}
	return m.renderPane(paneSpec{
		icon:          "📺",
		title:         "Stream Info",
		content:       content,
		width:         layout.width,
		contentHeight: layout.streamInfoContentHeight,
		padding:       1,
		accent:        m.theme.Success,
		focused:       true,
	})
}

func (m shellModel) streamInfoLines(width, height int) []formLine {
	if height <= 0 {
		return nil
	}

	var lines []formLine
	switch {
	case m.services.channelManager == nil:
		lines = []formLine{
			{text: streamInfoTitleRow, kind: formHeader},
			{text: " Unavailable: requires Twitch API credentials (client ID + OAuth token).", kind: formError},
			{text: " Run `twi login` to grant channel:manage:broadcast, then restart twi.", kind: formQuiet},
		}
	case m.streamInfo.loading && !m.streamInfo.loaded:
		lines = []formLine{{text: streamInfoTitleRow, kind: formHeader}, {text: " Loading current stream info...", kind: formQuiet}}
	case m.streamInfo.loadErr != "":
		lines = append(formLines(formHeader, streamInfoTitleRow), formLines(formError, wrapIndentedText("Load failed: "+m.streamInfo.loadErr, width)...)...)
		lines = append(lines, formLine{text: " Reopen the tab (alt+2) to retry.", kind: formQuiet})
	default:
		lines = m.streamInfoFieldLines(width)
	}

	out := padFormLines(lines, width, height)
	return out
}

func (m shellModel) streamInfoFieldLines(width int) []formLine {
	var lines []formLine
	switch {
	case m.streamInfo.saving:
		lines = formLines(formHeader, " Stream Info (saving...)")
	case m.streamInfo.saveErr != "":
		lines = formLines(formError, wrapIndentedText("Stream Info: save failed: "+m.streamInfo.saveErr, width)...)
	case m.streamInfo.saveNoChanges:
		lines = formLines(formHeader, " Stream Info: no changes to save")
	case m.streamInfo.saveOK:
		lines = formLines(formSuccess, " Stream Info: saved")
	default:
		lines = formLines(formHeader, " Stream Info (enter=edit/select category, ctrl+s=save, esc=dismiss)")
	}

	for field := streamInfoField(0); field < streamInfoFieldCount; field++ {
		prefix, kind := "  ", formField
		value := m.streamInfoFieldValue(field)
		if m.streamInfo.selected == field {
			prefix, kind = pickerSelectedPrefix, formSelected
			if m.streamInfo.editing {
				value = m.streamInfo.editor.String() + "█"
			}
		}
		lines = append(lines, formLine{text: fmt.Sprintf("%s%s: %s", prefix, streamInfoFieldLabels[field], value), kind: kind})
	}
	return lines
}
