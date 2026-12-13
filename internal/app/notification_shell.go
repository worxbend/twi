package app

import (
	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/app/widget"
	"github.com/worxbend/twi/internal/twitch"
)

func maybeNotifyForSystemEvent(m *shellModel, message twitch.ChatMessage) tea.Cmd {
	if !shouldNotifyForSystemEvent(*m, message) {
		return nil
	}
	if message.Channel == "" {
		message.Channel = activeChannelName(*m)
	}
	notification, ok := widget.SystemNotificationFromMessage(message)
	if !ok {
		return nil
	}
	deliver, ok, flush := m.notifications.Admit(notification)
	if !ok {
		return flush
	}
	return systemNotificationCommand(lifetimeContext(*m), m.services.systemNotifier, m.debugLogger, deliver)
}

func shouldNotifyForSystemEvent(m shellModel, message twitch.ChatMessage) bool {
	if _, ok := widget.SystemNotificationFromMessage(message); !ok {
		return false
	}
	if !messageTargetsActiveChannel(m, message) {
		return true
	}
	if !m.terminalFocused {
		return true
	}
	return m.focus != focusChat || anyOverlayOpen(m)
}
