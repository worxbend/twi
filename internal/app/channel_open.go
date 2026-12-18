package app

import (
	"context"
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/app/widget"
	"github.com/worxbend/twi/internal/livechat"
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
		cmd = joinChannelOnTransport(m, name)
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

// liveJoinUnavailableDetail is the status detail of a channel opened on a
// transport that cannot join after connecting, such as EventSub.
const liveJoinUnavailableDetail = "live join unavailable on this transport; add the channel to the startup list"

// channelTransportOpFailedMsg reports that the transport refused op, a join
// or a part, for channel.
type channelTransportOpFailedMsg struct {
	channel, op string
	err         error
}

// joinChannelOnTransport returns the join command, or nil when the transport
// cannot join; then the channel's status says so instead.
func joinChannelOnTransport(m *shellModel, channel string) tea.Cmd {
	cmd := runChannelTransportOp(*m, channel, "join", ChannelJoiner.JoinChannel, debugChannelJoinFailed)
	if cmd == nil {
		state := m.channels.statusOf(channel)
		state.Detail = liveJoinUnavailableDetail
		m.channels.applyConnectionStateTo(state)
	}
	return cmd
}

func partChannelOnTransport(m shellModel, channel string) tea.Cmd {
	return runChannelTransportOp(m, channel, "part", ChannelJoiner.PartChannel, debugChannelPartFailed)
}

// runChannelTransportOp runs op on the transport and reports a failure as
// channelTransportOpFailedMsg. It is nil when the transport cannot join.
func runChannelTransportOp(
	m shellModel,
	channel, name string,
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
			return channelTransportOpFailedMsg{channel: channel, op: name, err: err}
		}
		return nil
	}
}

// onChannelTransportOpFailed records a refused join or part in the activity
// log and marks a channel whose join failed as failed. A failed part changes
// no status: its channel is closed, or was opened again and joined anew.
// applyConnectionStateTo drops the status of a channel closed since.
func onChannelTransportOpFailed(m *shellModel, msg channelTransportOpFailedMsg) {
	detail := msg.op + " failed: " + livechat.SafeDetail(msg.err)
	at := m.now()
	if msg.op == "join" {
		m.channels.applyConnectionStateTo(livechat.ConnectionState{
			Status: livechat.ConnectionFailed, Channel: msg.channel, Detail: detail, Err: msg.err, At: at,
		})
	}
	m.activity.Add(widget.ActivityEntry{
		Kind: widget.ActivityChannel,
		Text: fmt.Sprintf("#%s %s", msg.channel, detail),
		At:   at,
	})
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
