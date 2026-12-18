package widget

import (
	"time"

	"github.com/worxbend/twi/internal/livechat"
	"github.com/worxbend/twi/internal/theme"
)

// A status notice is the status line's short-lived feedback for an action
// that is not a chat send: a clip, a display toggle, a preference save, a
// draft cut at Twitch's limit, enter with no channel open. Notices live
// apart from a channel's sendPipeline, so the composer's send state and
// feedback keep meaning chat delivery only. The shell keeps one global
// notice (shellSettings.notice) and each channel one of its own
// (composerDraft.notice).

// NoticeKind says what a notice reports. It picks the notice's colour, and a
// progress notice waits for its result instead of expiring.
type NoticeKind int

const (
	NoticeInfo NoticeKind = iota
	NoticeProgress
	NoticeSuccess
	NoticeError
)

// StatusNoticeLifetime is how long a finished notice stays in the status
// line, measured on the frame clock.
const StatusNoticeLifetime = 10 * time.Second

// StatusNotice is one notice. At is the frame clock when it was raised.
type StatusNotice struct {
	Kind NoticeKind
	Text string
	At   time.Time
}

// Visible reports whether the notice still shows at now, a frame clock time.
// The zero time means the frame clock is stopped (motion off), and then a
// notice stays until another replaces it, as it has no clock to expire by.
func (n StatusNotice) Visible(now time.Time) bool {
	switch {
	case n.Text == "":
		return false
	case n.Kind == NoticeProgress, now.IsZero():
		return true
	default:
		return now.Sub(n.At) < StatusNoticeLifetime
	}
}

// LiveNotices keeps the notices still visible at now, in order.
func LiveNotices(now time.Time, notices ...StatusNotice) []StatusNotice {
	live := make([]StatusNotice, 0, len(notices))
	for _, notice := range notices {
		if notice.Visible(now) {
			live = append(live, notice)
		}
	}
	return live
}

// NoticeColor is the token a notice of kind is drawn in. Plain information
// stays quiet; progress, success and errors take their semantic colour.
func NoticeColor(kind NoticeKind, tokens theme.Tokens) string {
	switch kind {
	case NoticeProgress:
		return tokens.WarningText
	case NoticeSuccess:
		return tokens.SuccessText
	case NoticeError:
		return tokens.ErrorText
	default:
		return tokens.Muted
	}
}

// ConnectionStatusColor maps a channel's connection state onto the semantic
// token that should announce it.
func ConnectionStatusColor(status livechat.ConnectionStatus, tokens theme.Tokens) string {
	switch status {
	case livechat.ConnectionConnected:
		return tokens.SuccessText
	case livechat.ConnectionConnecting, livechat.ConnectionReconnecting:
		return tokens.WarningText
	case livechat.ConnectionDisconnected, livechat.ConnectionFailed:
		return tokens.ErrorText
	default:
		return tokens.Muted
	}
}
