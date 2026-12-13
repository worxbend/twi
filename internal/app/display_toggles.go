package app

import (
	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/app/widget"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/display"
)

// Display toggles let the chat surface be reshaped without leaving the app.
// Each one applies immediately and is saved through the preferences store,
// so a preference found by experimenting survives the next launch - the same
// round-trip the theme picker uses on enter. The save runs as a command, off
// the UI loop (preferences.go).
//
// Persisting is best-effort: a failed write leaves the runtime change in
// place and reports the reason in the status bar rather than reverting a
// change the user just asked for.

// cycleMessageLayout advances the chat layout: inline → grouped → compact.
func cycleMessageLayout(m *shellModel) tea.Cmd {
	switch m.display.messageLayout {
	case display.LayoutInline:
		m.display.messageLayout = display.LayoutGrouped
	case display.LayoutGrouped:
		m.display.messageLayout = display.LayoutCompact
	default:
		m.display.messageLayout = display.LayoutInline
	}
	return persistDisplayPreference(m, "layout "+string(m.display.messageLayout), func(prefs *config.UIPreferences) {
		prefs.MessageLayout = m.display.messageLayout
	})
}

// cycleBadgeMode advances badge rendering: glyph → text → off.
func cycleBadgeMode(m *shellModel) tea.Cmd {
	switch m.display.badgeMode {
	case display.BadgeModeGlyph:
		m.display.badgeMode = display.BadgeModeText
	case display.BadgeModeText:
		m.display.badgeMode = display.BadgeModeOff
	default:
		m.display.badgeMode = display.BadgeModeGlyph
	}
	return persistDisplayPreference(m, "badges "+string(m.display.badgeMode), func(prefs *config.UIPreferences) {
		prefs.BadgeMode = m.display.badgeMode
	})
}

// toggleEmoteHighlight turns the emote/emoji chip background on and off.
func toggleEmoteHighlight(m *shellModel) tea.Cmd {
	m.display.highlightEmotes = !m.display.highlightEmotes
	return persistDisplayPreference(m, onOffLabel("emote highlight", m.display.highlightEmotes), func(prefs *config.UIPreferences) {
		prefs.HighlightEmotes = m.display.highlightEmotes
	})
}

// toggleFullUsername turns the "DisplayName (login)" form on and off.
func toggleFullUsername(m *shellModel) tea.Cmd {
	m.display.fullUsername = !m.display.fullUsername
	return persistDisplayPreference(m, onOffLabel("full usernames", m.display.fullUsername), func(prefs *config.UIPreferences) {
		prefs.FullUsername = m.display.fullUsername
	})
}

func onOffLabel(name string, on bool) string {
	if on {
		return name + " on"
	}
	return name + " off"
}

// persistDisplayPreference applies mutate to the UI preferences, reports the
// change as the global status notice, and returns the command that saves
// them. A failed save replaces the notice when its result arrives.
func persistDisplayPreference(m *shellModel, label string, mutate func(*config.UIPreferences)) tea.Cmd {
	mutate(&m.settings.prefs)
	invalidateChatViewports(m)
	m.settings.notice = widget.StatusNotice{Kind: widget.NoticeInfo, Text: label, At: m.frames.lastFrameAt}
	return m.settings.saving.Save(label, m.settings.prefs)
}

// handleDisplayToggleKey routes the display-toggle hotkeys and returns the
// preferences save. It returns false when msg is not one of them so the
// caller can keep dispatching.
//
// The chosen keys avoid the control codes terminals reserve: ctrl+h is
// backspace, ctrl+i is tab, and ctrl+m is enter, so none of those can carry
// a binding here.
func handleDisplayToggleKey(m *shellModel, msg tea.KeyPressMsg) (bool, tea.Cmd) {
	var save tea.Cmd
	switch msg.String() {
	case "ctrl+g":
		save = cycleMessageLayout(m)
	case "ctrl+b":
		save = cycleBadgeMode(m)
	case "ctrl+y":
		save = toggleEmoteHighlight(m)
	case "ctrl+n":
		save = toggleFullUsername(m)
	default:
		return false, nil
	}
	m.after.clampScroll = true
	return true, save
}

// displayState is the set of rendering choices the display-toggle keys flip.
// They start from the config file and are changed live from the keyboard.
type displayState struct {
	messageLayout   display.LayoutMode
	badgeMode       display.BadgeMode
	highlightEmotes bool
	fullUsername    bool
}
