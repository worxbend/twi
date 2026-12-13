package app

import (
	"context"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/app/widget"
	"github.com/worxbend/twi/internal/broadcast"
	"github.com/worxbend/twi/internal/twitch"
)

// clipCreatedMsg is the result of a /clip command's Twitch Helix "Create
// Clip" call.
type clipCreatedMsg struct {
	channel       string
	broadcasterID string
	offsets       widget.ClipOffsets
	clip          broadcast.Clip
	err           error
}

// scheduleClipCreate creates a clip of the active channel's current stream.
// The channel's status notice carries progress and the result to the status
// line; a clip is not a chat message, so the composer's send state stays out
// of it.
func scheduleClipCreate(m *shellModel, state *channelState, offsets widget.ClipOffsets) tea.Cmd {
	if !m.services.broadcast.Has(broadcast.FeatureClips) {
		state.composer.notice = widget.StatusNotice{
			Kind: widget.NoticeError,
			Text: "clip: unavailable (requires Twitch API credentials; run `twi login`)",
			At:   m.frames.lastFrameAt,
		}
		return nil
	}

	channel := state.name
	target := broadcast.ClipTarget{Login: channel, ID: state.broadcaster.id}

	state.composer.notice = widget.StatusNotice{Kind: widget.NoticeProgress, Text: "clip: creating...", At: m.frames.lastFrameAt}

	return helixCommand(lifetimeContext(*m), m.services.broadcast, func(ctx context.Context, session *broadcast.Session) tea.Msg {
		result, err := session.CreateClip(ctx, target)
		return clipCreatedMsg{channel: channel, broadcasterID: result.BroadcasterID, offsets: offsets, clip: result.Clip, err: err}
	})
}

func onClipCreated(m *shellModel, msg clipCreatedMsg) {
	// The channel may have been closed while the clip was being created;
	// look it up rather than ensure so a late completion does not resurrect
	// a ghost channel the transport never joined.
	state, ok := m.channels.states[twitch.ChannelKey(msg.channel)]
	if !ok || state == nil {
		return
	}
	if msg.broadcasterID != "" {
		state.broadcaster.id = msg.broadcasterID
	}
	if msg.err != nil {
		state.composer.notice = widget.StatusNotice{
			Kind: widget.NoticeError,
			Text: "clip: " + clipErrorMessage(msg.err),
			At:   m.frames.lastFrameAt,
		}
		return
	}

	created := "clip created: " + msg.clip.EditURL
	activityText := "Clip created: " + msg.clip.EditURL
	if rangeLabel := widget.FormatClipOffsets(msg.offsets); rangeLabel != "" {
		created = "clip created (" + rangeLabel + ", trim in editor): " + msg.clip.EditURL
		activityText = "Clip created (" + rangeLabel + "): " + msg.clip.EditURL
	}
	state.composer.notice = widget.StatusNotice{Kind: widget.NoticeSuccess, Text: created, At: m.frames.lastFrameAt}
	m.activity.Add(widget.ActivityEntry{
		Kind:    widget.ActivityClip,
		Channel: msg.channel,
		Text:    activityText,
	})
}

// clipErrorMessage mirrors streamMarkersErrorMessage/streamInfoErrorMessage: a 401
// from Create Clip means the current token predates (or otherwise lacks)
// clips:edit, and a 404 means Twitch has nothing to clip because the
// broadcaster isn't currently live.
func clipErrorMessage(err error) string {
	return widget.HelixUserMessage(err, "your Twitch login is missing the clips:edit scope (or the token expired); run `twi login` to re-authenticate",
		widget.HelixErrorCase{Matches: broadcast.IsClipCreationUnavailable, Message: "clips aren't available: you are not currently live"})
}
