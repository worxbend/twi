package historytest

import (
	"slices"
	"time"

	"github.com/worxbend/twi/internal/history"
)

// recordTypeMessage is the record type a tail counts and a messages-only
// query returns.
const recordTypeMessage = "message"

// selects reports whether q's channel, channel-start, event and time filters
// keep r.
func selects(q history.Query, r history.StoredRecord) bool {
	channel := r.Record.Channel.Login
	if len(q.Channels) > 0 && !slices.Contains(q.Channels, channel) {
		return false
	}
	if r.Seq < q.ChannelStarts[channel] {
		return false
	}
	if !q.AllEvents && !visibleMessage(r) {
		return false
	}
	at := r.Record.EventAt
	if q.TimeField == history.TimeReceived {
		at = r.Record.ReceivedAt
	}
	return (q.Since.IsZero() || !at.Before(q.Since)) && (q.Until.IsZero() || at.Before(q.Until))
}

// visibleMessage reports whether r is a chat message moderation has not
// removed.
func visibleMessage(r history.StoredRecord) bool {
	return r.Record.Type == recordTypeMessage && !r.Record.Deleted
}

// lastPerChannel keeps the last n visible messages of each channel, in
// sequence order.
func lastPerChannel(records []history.StoredRecord, n int) []history.StoredRecord {
	kept := map[string]int{}
	var out []history.StoredRecord
	for i := len(records) - 1; i >= 0; i-- {
		r := records[i]
		channel := r.Record.Channel.Login
		if visibleMessage(r) && kept[channel] < n {
			kept[channel]++
			out = append(out, r)
		}
	}
	slices.Reverse(out)
	return out
}

// earliestReceived is the earliest receive time among records.
func earliestReceived(records []history.StoredRecord) time.Time {
	earliest := records[0].Record.ReceivedAt
	for _, r := range records[1:] {
		if r.Record.ReceivedAt.Before(earliest) {
			earliest = r.Record.ReceivedAt
		}
	}
	return earliest
}
