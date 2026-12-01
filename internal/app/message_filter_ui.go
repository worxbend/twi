package app

import "strings"

type messageFilterDefinition struct {
	filter   messageFilter
	label    string
	shortcut string
	keywords []string
}

var messageFilterDefinitions = []messageFilterDefinition{
	{
		filter:   messageFilterMentions,
		label:    "mentions",
		shortcut: "1",
		keywords: []string{"mention", "mentions", "at"},
	},
	{
		filter:   messageFilterRoles,
		label:    "roles",
		shortcut: "2",
		keywords: []string{"broadcaster", "moderator", "mod", "vip", "role", "roles"},
	},
	{
		filter:   messageFilterNotices,
		label:    "notices",
		shortcut: "3",
		keywords: []string{"notice", "notices", "system", "moderation"},
	},
	{
		filter:   messageFilterErrors,
		label:    "errors",
		shortcut: "4",
		keywords: []string{"error", "errors", "failed", "failure", "disconnect"},
	},
}

func (s messageFilterSet) summary() string {
	if !s.active() {
		return ""
	}
	labels := make([]string, 0, len(messageFilterDefinitions))
	for _, def := range messageFilterDefinitions {
		if s.enabled(def.filter) {
			labels = append(labels, def.label)
		}
	}
	return strings.Join(labels, ",")
}

func messageFilterForShortcutRune(r rune) (messageFilter, bool) {
	for _, def := range messageFilterDefinitions {
		if def.shortcut == string(r) {
			return def.filter, true
		}
	}
	return 0, false
}

func toggleActiveMessageFilter(m *shellModel, filter messageFilter) {
	state := activeChannelState(*m)
	state.messageFilters.toggle(filter)
	state.timeline.viewport.Invalidate()
	m.after.refreshActiveChannel()
}

func resetActiveMessageFilters(m *shellModel) {
	state := activeChannelState(*m)
	if !state.messageFilters.active() {
		return
	}
	state.messageFilters.reset()
	state.timeline.viewport.Invalidate()
	m.after.refreshActiveChannel()
}
