package app

import (
	"context"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/broadcast"
	"github.com/worxbend/twi/internal/twitch"
)

// clipCreatedMsg is the result of a /clip command's Twitch Helix "Create
// Clip" call.
type clipCreatedMsg struct {
	channel       string
	broadcasterID string
	offsets       clipOffsets
	clip          broadcast.Clip
	err           error
}

// scheduleClipCreate creates a clip of the active channel's current stream.
// The channel's status notice carries progress and the result to the status
// line; a clip is not a chat message, so the composer's send state stays out
// of it.
func (m *shellModel) scheduleClipCreate(state *channelState, offsets clipOffsets) tea.Cmd {
	if !m.services.broadcast.Has(broadcast.FeatureClips) {
		state.notice = statusNotice{kind: noticeError, text: "clip: unavailable (requires Twitch API credentials; run `twi login`)", at: m.frames.lastFrameAt}
		return nil
	}

	channel := state.name
	target := broadcast.ClipTarget{Login: channel, ID: state.broadcaster.id}

	state.notice = statusNotice{kind: noticeProgress, text: "clip: creating...", at: m.frames.lastFrameAt}

	return helixCommand(m.lifetimeContext(), m.services.broadcast, func(ctx context.Context, session *broadcast.Session) tea.Msg {
		result, err := session.CreateClip(ctx, target)
		return clipCreatedMsg{channel: channel, broadcasterID: result.BroadcasterID, offsets: offsets, clip: result.Clip, err: err}
	})
}

func (m shellModel) applyClipCreated(msg clipCreatedMsg) shellModel {
	// The channel may have been closed while the clip was being created;
	// look it up rather than ensure so a late completion does not resurrect
	// a ghost channel the transport never joined.
	state, ok := m.channels.states[twitch.ChannelKey(msg.channel)]
	if !ok || state == nil {
		return m
	}
	if msg.broadcasterID != "" {
		state.broadcaster.id = msg.broadcasterID
	}
	if msg.err != nil {
		state.notice = statusNotice{kind: noticeError, text: "clip: " + clipErrorMessage(msg.err), at: m.frames.lastFrameAt}
		return m
	}

	created := "clip created: " + msg.clip.EditURL
	if rangeLabel := formatClipOffsets(msg.offsets); rangeLabel != "" {
		created = "clip created (" + rangeLabel + ", trim in editor): " + msg.clip.EditURL
	}
	state.notice = statusNotice{kind: noticeSuccess, text: created, at: m.frames.lastFrameAt}

	activityText := "Clip created: " + msg.clip.EditURL
	if rangeLabel := formatClipOffsets(msg.offsets); rangeLabel != "" {
		activityText = "Clip created (" + rangeLabel + "): " + msg.clip.EditURL
	}
	m.appendActivity(activityEntry{
		Kind:    activityClip,
		Channel: msg.channel,
		Text:    activityText,
	})
	return m
}

// clipErrorMessage mirrors streamMarkersErrorMessage/streamInfoErrorMessage: a 401
// from Create Clip means the current token predates (or otherwise lacks)
// clips:edit, and a 404 means Twitch has nothing to clip because the
// broadcaster isn't currently live.
func clipErrorMessage(err error) string {
	return helixUserMessage(err, "your Twitch login is missing the clips:edit scope (or the token expired); run `twi login` to re-authenticate",
		helixErrorCase{matches: broadcast.IsClipCreationUnavailable, message: "clips aren't available: you are not currently live"})
}
