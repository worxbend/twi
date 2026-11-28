package history

import (
	"errors"
	"time"

	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/twitch"
)

// normalizeObserved rejects a record history must not store and fills the
// fields history owns: schema version, canonical channel login, receive and
// event times, and the history source. now is the receive time of a record
// that lacks one.
func normalizeObserved(r automation.Record, now time.Time) (automation.Record, error) {
	if kindOf(r) == kindSendResult || r.Source == automation.SourceLocal {
		return r, errors.New("only observed records may enter history")
	}
	r.SchemaVersion = 1
	channel, err := twitch.ParseChannel(r.Channel.Login)
	if err != nil {
		return r, err
	}
	r.Channel.Login = channel.String()
	if r.ReceivedAt.IsZero() {
		r.ReceivedAt = now
	}
	if r.EventAt.IsZero() {
		r.EventAt = r.ReceivedAt
		r.TimeSource = automation.TimeSourceReceived
	}
	r.Source = automation.SourceHistory
	r.Cursor = nil
	return r, nil
}

func redact(r *automation.Record) {
	r.Text = ""
	r.Fragments = nil
	r.SystemText = ""
	r.NoticeParameters = nil
	if r.Reply != nil {
		r.Reply.Text = ""
	}
}
