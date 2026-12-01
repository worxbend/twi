package app

import (
	"fmt"
	"strings"

	"github.com/worxbend/twi/internal/twitch"
)

// openChannel adds a channel to the open set, makes it active, and asks the
// transport to join it. A transport that cannot join on a live connection
// (the mock source, or one that is momentarily disconnected) is not an
// error: the channel is still tracked locally and the next reconnect picks
// it up, so opening never fails in a way the user has to recover from.
func openChannel(m *shellModel, channel string) {
	name := twitch.NormalizeChannel(channel)
	if name == "" {
		return
	}
	alreadyOpen := channelIsOpen(*m, name)
	if !m.channels.open(name) {
		return
	}
	m.after.refreshActiveChannel()
	if !alreadyOpen {
		joinChannelOnTransport(*m, name)
		m.activity.Add(activityEntry{
			Kind: activityChannel,
			Text: fmt.Sprintf("opened #%s", name),
		})
	}
	debugChannelOpened(*m, name)
}

// closeChannel leaves a channel and drops its buffered messages. Closing the
// last open channel is allowed and lands on the empty state rather than
// quitting: the session still has a connection, a composer, and a picker.
func closeChannel(m *shellModel, channel string) {
	name := twitch.NormalizeChannel(channel)
	if name == "" || !channelIsOpen(*m, name) {
		return
	}
	if !m.channels.part(name) {
		return
	}
	partChannelOnTransport(*m, name)
	m.activity.Add(activityEntry{
		Kind: activityChannel,
		Text: fmt.Sprintf("closed #%s", name),
	})
	clampSidebarSelection(m)
	m.after.refreshActiveChannel()
	debugChannelClosed(*m, name)
}

func channelIsOpen(m shellModel, channel string) bool {
	_, ok := m.channels.states[twitch.ChannelKey(channel)]
	return ok
}

func joinChannelOnTransport(m shellModel, channel string) {
	joiner, ok := m.services.client.(ChannelJoiner)
	if !ok {
		return
	}
	if err := joiner.JoinChannel(lifetimeContext(m), channel); err != nil {
		debugChannelJoinFailed(m, channel, err)
	}
}

func partChannelOnTransport(m shellModel, channel string) {
	joiner, ok := m.services.client.(ChannelJoiner)
	if !ok {
		return
	}
	if err := joiner.PartChannel(lifetimeContext(m), channel); err != nil {
		debugChannelPartFailed(m, channel, err)
	}
}

// composerChannelCommand recognizes the composer's own "/channels" command
// (and its "/channel" singular form). Unlike /clip it never reaches Twitch:
// it opens a local overlay, or opens a named channel directly when one is
// given, so "/channels alpha" is a one-line way in.
func composerChannelCommand(text string) (channel string, ok bool) {
	fields := strings.Fields(strings.TrimSpace(text))
	if len(fields) == 0 {
		return "", false
	}
	if !strings.EqualFold(fields[0], "/channels") && !strings.EqualFold(fields[0], "/channel") {
		return "", false
	}
	if len(fields) == 1 {
		return "", true
	}
	return twitch.NormalizeChannel(fields[1]), true
}

// switchChannelBy moves the active channel delta places along the open set.
func switchChannelBy(m *shellModel, delta int) {
	if m.channels.switchBy(delta) {
		m.after.refreshActiveChannel()
	}
}

// switchChannel makes channel the active one.
func switchChannel(m *shellModel, channel string) {
	if m.channels.setActive(channel) {
		m.after.refreshActiveChannel()
	}
}
