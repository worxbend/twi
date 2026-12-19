package app

import (
	"strconv"
	"strings"

	"github.com/worxbend/twi/internal/app/chrome"
	"github.com/worxbend/twi/internal/app/widget"
)

// activityLogView renders the right-hand activity log column: raids,
// subs/resubs/gift subs (from IRC, via widget.ActivityLog.RecordMessage), and
// new followers (from polling and diffing Get Channel Followers, via
// widget.ActivityLog.RecordNewFollowers) - most recent entries at the bottom,
// matching chat's own bottom-anchored scroll convention. A run of joins or
// leaves shows as one row (widget.ActivityRows), but the title still counts
// the entries the log holds (at most widget.MaxActivityEntries), not the
// rows on screen.
func activityLogView(m shellModel, layout shellLayout) string {
	if layout.activityWidth <= 0 {
		return ""
	}
	contentWidth := max(layout.activityWidth-2, 1)
	height := max(layout.columnContentHeight(), 0)
	entries := m.activity.Entries
	rows := widget.ActivityRows(make([]widget.ActivityRow, 0, min(height, len(entries))), entries, height)

	look := widget.ActivityLook{Inks: &m.theme.activity, Width: contentWidth, ActiveChannel: m.channels.activeName()}
	tagColors := rowCacheOf(m)
	lines := make([]string, 0, height)
	for _, row := range rows {
		// A background channel's tag takes the channel's identity color.
		tagColor := ""
		if look.Tagged(row.Entry.Channel) {
			tagColor = cachedIdentityColor(tagColors, row.Entry.Channel, m.theme.Palette)
		}
		lines = append(lines, look.Line(row, tagColor))
	}
	lines = widget.PadRows(lines, contentWidth, height)

	return renderPane(m, chrome.PaneSpec{
		Icon:          chrome.PaneIcon(chrome.PaneActivity),
		Title:         "Activity · " + strconv.Itoa(len(entries)),
		Content:       strings.Join(lines, "\n"),
		Width:         layout.activityWidth,
		ContentHeight: height,
		Accent:        m.frameAccent(),
	})
}
