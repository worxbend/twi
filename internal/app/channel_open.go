package app

import (
	"context"
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/app/widget"
	"github.com/worxbend/twi/internal/twitch"
)

// openChannel adds a channel to the open set, makes it active, and returns a
// command to join it on the transport asynchronously.
func openChannel(m *shellModel, channel string) tea.Cmd {
	name := twitch.NormalizeChannel(channel)
	if name == "" {
		return nil
	}
	alreadyOpen := channelIsOpen(*m, name)
	if !m.channels.open(name) {
		return nil
	}
	m.after.refreshActiveChannel()
	var cmd tea.Cmd
	if !alreadyOpen {
		cmd = joinChannelOnTransport(*m, name)
		m.activity.Add(widget.ActivityEntry{
			Kind: widget.ActivityChannel,
			Text: fmt.Sprintf("opened #%s", name),
		})
	}
	debugChannelOpened(*m, name)
	return cmd
}

// closeChannel leaves a channel, drops its buffered state, and returns a
// command to part it on the transport asynchronously.
func closeChannel(m *shellModel, channel string) tea.Cmd {
	name := twitch.NormalizeChannel(channel)
	if name == "" || !channelIsOpen(*m, name) {
		return nil
	}
	if !m.channels.part(name) {
		return nil
	}
	m.emotes.forget(twitch.ChannelKey(name))
	cmd := partChannelOnTransport(*m, name)
	m.activity.Add(widget.ActivityEntry{
		Kind: widget.ActivityChannel,
		Text: fmt.Sprintf("closed #%s", name),
	})
	clampSidebarSelection(m)
	m.after.refreshActiveChannel()
	debugChannelClosed(*m, name)
	return cmd
}

func channelIsOpen(m shellModel, channel string) bool {
	_, ok := m.channels.states[twitch.ChannelKey(channel)]
	return ok
}

func joinChannelOnTransport(m shellModel, channel string) tea.Cmd {
	return runChannelTransportOp(m, channel, ChannelJoiner.JoinChannel, debugChannelJoinFailed)
}

func partChannelOnTransport(m shellModel, channel string) tea.Cmd {
	return runChannelTransportOp(m, channel, ChannelJoiner.PartChannel, debugChannelPartFailed)
}

func runChannelTransportOp(
	m shellModel,
	channel string,
	op func(ChannelJoiner, context.Context, string) error,
	onErr func(shellModel, string, error),
) tea.Cmd {
	joiner, ok := m.services.client.(ChannelJoiner)
	if !ok {
		return nil
	}
	lifetime := lifetimeContext(m)
	mu := m.channelOpMu
	return func() tea.Msg {
		if mu != nil {
			mu.Lock()
			defer mu.Unlock()
		}
		ctx, cancel := context.WithTimeout(lifetime, twitchRequestTimeout)
		defer cancel()
		if err := op(joiner, ctx, channel); err != nil {
			onErr(m, channel, err)
		}
		return nil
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
