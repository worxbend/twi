package app

import (
	"time"

	"github.com/worxbend/twi/internal/app/chrome"
	"github.com/worxbend/twi/internal/app/widget"
)

func statusLine(m shellModel, width int) string {
	return chrome.RenderStatusBar(m.statusSnapshot(), width, tokens(m))
}

// statusSnapshot reads what the status bar shows from the model, at the
// animation clock's last tick.
func (m shellModel) statusSnapshot() chrome.StatusSnapshot {
	return statusSnapshotAt(m, metricsNow(m), m.debugRecording)
}

// statusSnapshotAt is statusSnapshot at now, a frame clock time, with
// debugRecording standing for cfg.Debug.Enabled, twi's own debug-log
// recording and the only "recording" concept this app has.
func statusSnapshotAt(m shellModel, now time.Time, debugRecording bool) chrome.StatusSnapshot {
	active := activeChannelState(m)
	return chrome.StatusSnapshot{
		History: chrome.History{Recording: m.recorder != nil, Err: m.recorderError},
		Stream:  statusStream(active, now),
		Account: statusAccount(m, active.name),
		Vitals: chrome.Vitals{
			CPU: m.runtime.cpuPercent, CPUKnown: m.runtime.cpuAvailable,
			MemoryMB: m.runtime.memoryMB, FPS: fps(m), ChatKBps: chatBitrateBps(m) / 1024,
		},
		Channel: chrome.StatusChannel{
			Open:   !m.channels.empty(),
			Status: active.status.Status,
			Detail: active.status.Detail,
			Count:  m.channels.channelCount(),
			Unread: m.channels.totalUnread(),
		},
		Alerts: chrome.StatusAlerts{
			Dropped:       droppedMessageCount(m),
			Malformed:     malformedNotificationCount(m.services.client),
			PendingClear:  m.pendingClearChat,
			Notification:  m.notifications.Last,
			FilterSummary: active.messageFilters.Summary(),
		},
		Notices:    widget.LiveNotices(m.frames.lastFrameAt, active.composer.notice, m.settings.notice),
		SendStatus: active.sending.statusText(),
		Focus:      focusName(m),
		Animation:  m.motion.mode(),
		Pulse:      chrome.Pulse(now),
		DebugRec:   debugRecording,
	}
}

// statusStream is the active channel's broadcast status. Before a Get
// Streams result it is unknown, and claiming OFFLINE would be a false
// signal. now is the zero time before the animation clock's first tick, and
// then the uptime holds at 0:00 instead of reading the wall clock.
func statusStream(active *channelState, now time.Time) chrome.Stream {
	stream := active.stream
	return chrome.Stream{
		Known:   stream.known,
		Live:    stream.live,
		Uptime:  chrome.LiveElapsed(now, stream.since),
		Viewers: stream.viewerCount,
	}
}

// statusAccount is the logged-in account's follower and subscriber counts.
// They are that account's, not the active channel's, so next to another
// channel's viewers they would read as that channel's: they show only while
// the account's own channel is active.
func statusAccount(m shellModel, channel string) chrome.Account {
	if !isOwnChannel(channel, m.settings.identity.Login) {
		return chrome.Account{}
	}
	return chrome.Account{
		Followers: m.metrics.followerCount, FollowersKnown: m.metrics.followerCountKnown,
		Subs: m.metrics.subscriberCount, SubsKnown: m.metrics.subscriberCountKnown,
	}
}

// metricsNow returns the animation clock's last tick time (the zero time
// before the first tick): status metrics hold still without frame ticks.
// Like shellModel.now it never reads the wall clock, because View() must
// stay a pure function of model state, matching how the rest of the app
// (chat reveal, scene flash) is tested with an injectable clock.
func metricsNow(m shellModel) time.Time {
	return m.frames.lastFrameAt
}
