package app

import "time"

// A status notice is the status line's short-lived feedback for an action
// that is not a chat send: a clip, a display toggle, a preference save, a
// draft cut at Twitch's limit, enter with no channel open. Notices live
// apart from a channel's sendPipeline, so the composer's send state and
// feedback keep meaning chat delivery only. The shell keeps one global
// notice (shellSettings.notice) and each channel one of its own
// (composerDraft.notice).

// noticeKind says what a notice reports. It picks the notice's colour, and a
// progress notice waits for its result instead of expiring.
type noticeKind int

const (
	noticeInfo noticeKind = iota
	noticeProgress
	noticeSuccess
	noticeError
)

// statusNoticeLifetime is how long a finished notice stays in the status
// line, measured on the frame clock.
const statusNoticeLifetime = 10 * time.Second

// statusNotice is one notice. at is the frame clock when it was raised.
type statusNotice struct {
	kind noticeKind
	text string
	at   time.Time
}

// visible reports whether the notice still shows at now, a frame clock time.
// The zero time means the frame clock is stopped (motion off), and then a
// notice stays until another replaces it, as it has no clock to expire by.
func (n statusNotice) visible(now time.Time) bool {
	switch {
	case n.text == "":
		return false
	case n.kind == noticeProgress, now.IsZero():
		return true
	default:
		return now.Sub(n.at) < statusNoticeLifetime
	}
}

// liveNotices keeps the notices still visible at now, in order.
func liveNotices(now time.Time, notices ...statusNotice) []statusNotice {
	live := make([]statusNotice, 0, len(notices))
	for _, notice := range notices {
		if notice.visible(now) {
			live = append(live, notice)
		}
	}
	return live
}
