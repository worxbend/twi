package app

import (
	"fmt"
	"strings"

	"github.com/worxbend/twi/internal/termtext"
	"github.com/worxbend/twi/internal/theme"
)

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
		lines = append(lines, termtext.Fit("", contentWidth))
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
		value = termtext.Fit(value, min(termtext.Width(value), clampMin(width-used, 0)))
		if value == "" {
			return
		}
		builder.WriteString(paneStyledText(value, foreground, m.theme.Surface, bold))
		used += termtext.Width(value)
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
