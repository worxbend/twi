package history

import (
	"errors"
	"time"

	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/twitch"
)

// StoredRecord is one persisted history row: the sequence the store assigned
// and the published record it holds (ADR 0011). The sequence orders rows and
// positions cursors and checkpoints; it is not part of the published record.
type StoredRecord struct {
	Seq    int64
	Record automation.Record
}

// NormalizeObserved rejects a record history must not store and fills the
// fields history owns: schema version, canonical channel login, receive and
// event times, and the history source. now is the receive time of a record
// that lacks one.
func NormalizeObserved(r automation.Record, now time.Time) (automation.Record, error) {
	if KindOf(r) == KindSendResult || r.Source == automation.SourceLocal {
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

// Redact clears the chat text moderation removes from r: text, fragments,
// system text, notice parameters and the reply preview.
func Redact(r *automation.Record) {
	r.Text = ""
	r.Fragments = nil
	r.SystemText = ""
	r.NoticeParameters = nil
	RedactReply(r)
}

// RedactReply clears the reply preview on r without mutating a caller-owned
// Reply struct.
func RedactReply(r *automation.Record) {
	if r.Reply == nil {
		return
	}
	reply := *r.Reply
	reply.Text = ""
	r.Reply = &reply
}

// AppendResult describes one input record after its entire batch commits.
// Seq is 0 when the record was not inserted.
type AppendResult struct {
	StoredRecord
	Inserted bool
}
