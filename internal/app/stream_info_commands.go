package app

import (
	"context"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/app/widget"
	"github.com/worxbend/twi/internal/broadcast"
)

type streamInfoLoadedMsg struct {
	info broadcast.ChannelInfo
	err  error
}

type streamInfoSavedMsg struct {
	info      broadcast.ChannelInfo
	err       error
	noChanges bool
}

// scheduleStreamInfoLoad fetches the logged-in broadcaster's current channel
// info the first time the Stream Info tab opens (or after a failed load).
// The broadcast session resolves the broadcaster ID once and reuses it.
func scheduleStreamInfoLoad(m *shellModel) tea.Cmd {
	if !m.services.broadcast.Has(broadcast.FeatureChannelInfo) {
		m.streamInfo.load = failedResult("Stream Info requires Twitch API credentials (client ID + OAuth token); run `twi login`.")
		return nil
	}
	if m.streamInfo.load.status == asyncInFlight {
		return nil
	}
	m.streamInfo.load = asyncResult{status: asyncInFlight}

	return helixCommand(lifetimeContext(*m), m.services.broadcast, func(ctx context.Context, session *broadcast.Session) tea.Msg {
		info, err := session.ChannelInfo(ctx)
		return streamInfoLoadedMsg{info: info, err: err}
	})
}

func onStreamInfoLoaded(m *shellModel, msg streamInfoLoadedMsg) {
	if msg.err != nil {
		m.streamInfo.load = failedResult(streamInfoErrorMessage(msg.err))
		return
	}
	m.streamInfo.load = asyncResult{status: asyncSucceeded}
	m.streamInfo.loaded = true
	m.streamInfo.seed(msg.info)
}

// scheduleStreamInfoSave diffs the working field values against the last
// confirmed snapshot and sends only the changed fields to Twitch. The
// category's Twitch game ID is always already known - it's only ever set by
// picking a real category in the category picker (category_picker.go), never
// typed - so no name->ID resolution is needed here.
func scheduleStreamInfoSave(m *shellModel) tea.Cmd {
	if !m.services.broadcast.Has(broadcast.FeatureChannelInfo) || m.streamInfo.save.status == asyncInFlight {
		return nil
	}
	if m.services.broadcast.KnownSelfID() == "" {
		m.streamInfo.save = failedResult("Cannot save yet: stream info has not finished loading. Reopen the tab (alt+2) to retry.")
		return nil
	}

	update, next := m.streamInfo.diffChannelInfo()

	m.streamInfo.save = asyncResult{status: asyncInFlight}

	return helixCommand(lifetimeContext(*m), m.services.broadcast, func(ctx context.Context, session *broadcast.Session) tea.Msg {
		if update.IsEmpty() {
			return streamInfoSavedMsg{info: next, noChanges: true}
		}
		if err := session.UpdateChannelInfo(ctx, update); err != nil {
			return streamInfoSavedMsg{err: err}
		}
		return streamInfoSavedMsg{info: next}
	})
}

func onStreamInfoSaved(m *shellModel, msg streamInfoSavedMsg) {
	if msg.err != nil {
		m.streamInfo.save = failedResult(streamInfoErrorMessage(msg.err))
		return
	}
	m.streamInfo.save = asyncResult{status: asyncSucceeded}
	if msg.noChanges {
		m.streamInfo.save.status = asyncNoChange
	}
	m.streamInfo.seed(msg.info)
}

// streamInfoErrorMessage turns a Twitch channel-info error into user-facing
// text. A 401 from Get/Modify Channel Information means the current token
// predates (or otherwise lacks) channel:manage:broadcast - re-running `twi
// login` is the actual fix, so say so directly instead of showing the raw
// Twitch JSON body.
func streamInfoErrorMessage(err error) string {
	return widget.HelixUserMessage(err, "Your Twitch login is missing the channel:manage:broadcast scope (or the token expired). Run `twi login` to re-authenticate, then reopen this tab (alt+2).")
}
