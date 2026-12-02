package app

import tea "charm.land/bubbletea/v2"

// composerCommand is offered the draft before it is sent. A command that
// claims it (handled) runs in place of the send, so slash commands never
// reach Twitch. A draft with bad arguments is still claimed, and the command
// reports the error instead of the draft going out as chat. A command that
// does not claim the draft must leave the model unchanged: the caller keeps
// going, and there is no old copy to hand back.
type composerCommand func(m *shellModel, state *channelState, draft string) (cmd tea.Cmd, handled bool)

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
func channelsCommand(m *shellModel, state *channelState, draft string) (tea.Cmd, bool) {
	channel, ok := composerChannelCommand(draft)
	if !ok {
		return nil, false
	}
	state.composer.clearDraft()
	if channel == "" {
		return openChannelPicker(m), true
	}
	openChannel(m, channel)
	return nil, true
}

// requireOpenChannel claims every draft while no channel is open, keeping
// it in the composer and saying how to open one.
func requireOpenChannel(m *shellModel, state *channelState, _ string) (tea.Cmd, bool) {
	if !m.channels.empty() {
		return nil, false
	}
	state.composer.notice = statusNotice{
		Kind: noticeError,
		Text: "no channel open: /channels or " + channelPickerKeyHint,
		At:   m.frames.lastFrameAt,
	}
	return nil, true
}

// clipCommand claims /clip, which asks Twitch for a clip of the active
// channel's stream. A clip is not a reply, so it drops the reply target.
func clipCommand(m *shellModel, state *channelState, draft string) (tea.Cmd, bool) {
	offsets, ok, parseErr := parseClipCommand(draft)
	if !ok {
		return nil, false
	}
	if parseErr != nil {
		state.composer.notice = statusNotice{Kind: noticeError, Text: "clip: " + parseErr.Error(), At: m.frames.lastFrameAt}
		return nil, true
	}
	state.composer.clearDraft()
	state.composer.replyTo = nil
	return scheduleClipCreate(m, state, offsets), true
}
