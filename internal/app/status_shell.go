package app

import "github.com/worxbend/twi/internal/app/widget"

func statusLine(m shellModel, width int) string {
	return widget.RenderStatusBar(m.statusSnapshot(), width, tokens(m))
}

// statusSnapshot reads what the status bar shows from the model.
func (m shellModel) statusSnapshot() widget.StatusSnapshot {
	active := activeChannelState(m)
	return widget.StatusSnapshot{
		Recording:   m.recorder != nil,
		RecorderErr: m.recorderError,
		Metrics:     statusMetricParts(m, metricsNow(m), m.debugRecording),
		Live:        active.stream.live,
		Channel: widget.StatusChannel{
			Open:   !m.channels.empty(),
			Name:   active.name,
			Status: active.status.Status,
			Detail: active.status.Detail,
			Count:  m.channels.channelCount(),
			Unread: m.channels.totalUnread(),
		},
		Alerts: widget.StatusAlerts{
			Dropped:       droppedMessageCount(m),
			Malformed:     malformedNotificationCount(m.services.client),
			PendingClear:  m.pendingClearChat,
			Notification:  m.notifications.Last,
			FilterSummary: active.messageFilters.Summary(),
		},
		Notices:    widget.LiveNotices(m.frames.lastFrameAt, active.composer.notice, m.settings.notice),
		SendStatus: active.sending.statusText(),
		Focus:      focusName(m),
		Animation:  m.motion.mode(),
	}
}
