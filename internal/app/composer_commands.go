package app

import tea "charm.land/bubbletea/v2"

// composerCommand is offered the draft before it is sent. A command that
// claims it (handled) runs in place of the send, so slash commands never
// reach Twitch. A draft with bad arguments is still claimed, and the command
// reports the error instead of the draft going out as chat.
type composerCommand func(m shellModel, state *channelState, draft string) (next shellModel, cmd tea.Cmd, handled bool)

// composerCommands are tried in order. /channels comes before the
// no-channel guard because it is how a channel gets opened; a new command
// (/marker, /title) is a new entry after the guard.
var composerCommands = []composerCommand{
	channelsCommand,
	requireOpenChannel,
	clipCommand,
}

// channelsCommand claims /channels: bare, it opens the picker; with a name,
// it opens that channel directly.
func channelsCommand(m shellModel, state *channelState, draft string) (shellModel, tea.Cmd, bool) {
	channel, ok := composerChannelCommand(draft)
	if !ok {
		return m, nil, false
	}
	state.composer.clearDraft()
	if channel == "" {
		cmd := openChannelPicker(&m)
		return m, cmd, true
	}
	openChannel(&m, channel)
	return m, nil, true
}

// requireOpenChannel claims every draft while no channel is open, keeping
// it in the composer and saying how to open one.
func requireOpenChannel(m shellModel, state *channelState, _ string) (shellModel, tea.Cmd, bool) {
	if !m.channels.empty() {
		return m, nil, false
	}
	state.composer.notice = statusNotice{
		kind: noticeError,
		text: "no channel open: /channels or " + channelPickerKeyHint,
		at:   m.frames.lastFrameAt,
	}
	return m, nil, true
}

// clipCommand claims /clip, which asks Twitch for a clip of the active
// channel's stream. A clip is not a reply, so it drops the reply target.
func clipCommand(m shellModel, state *channelState, draft string) (shellModel, tea.Cmd, bool) {
	offsets, ok, parseErr := parseClipCommand(draft)
	if !ok {
		return m, nil, false
	}
	if parseErr != nil {
		state.composer.notice = statusNotice{kind: noticeError, text: "clip: " + parseErr.Error(), at: m.frames.lastFrameAt}
		return m, nil, true
	}
	state.composer.clearDraft()
	state.composer.replyTo = nil
	cmd := scheduleClipCreate(&m, state, offsets)
	return m, cmd, true
}
