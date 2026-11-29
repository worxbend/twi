package history

import (
	"errors"
	"time"
)

// TimeField selects the time a Query's Since and Until bound.
type TimeField uint8

const (
	// TimeEvent bounds the time the event happened; it is the zero value.
	TimeEvent TimeField = iota
	// TimeReceived bounds the time the recorder received the event.
	TimeReceived
)

// ParseTimeField reads a --time-field value: "event" or "received".
func ParseTimeField(name string) (TimeField, error) {
	switch name {
	case "event":
		return TimeEvent, nil
	case "received":
		return TimeReceived, nil
	}
	return TimeEvent, errors.New("time field must be event or received")
}

// Column is the events and retention_state column that holds the field.
func (f TimeField) Column() (string, error) {
	switch f {
	case TimeEvent:
		return "event_at", nil
	case TimeReceived:
		return "received_at", nil
	}
	return "", errors.New("invalid time field")
}

// Validate rejects a selection no store can answer: an unknown TimeField,
// ChannelStarts without the Channels they start, a negative Last, or Until
// before Since. read, TailBoundary and CheckRetention call it first.
func (q Query) Validate() error {
	if _, err := q.TimeField.Column(); err != nil {
		return err
	}
	if len(q.ChannelStarts) > 0 && len(q.Channels) == 0 {
		return errors.New("channel starts require explicit channels")
	}
	if q.Last < 0 {
		return errors.New("last must not be negative")
	}
	if !q.Until.IsZero() && q.Until.Before(q.Since) {
		return errors.New("until must not be before since")
	}
	return nil
}

// TailSelection describes a fixed snapshot's per-channel message boundary without
// loading payloads. Controls are selected later by the caller's AllEvents setting.
type TailSelection struct {
	HighWater int64
	Starts    map[string]int64
	Received  map[string]time.Time
	Counts    map[string]int64
	Warnings  []error
}

type Query struct {
	Channels                []string
	Last                    int
	Since, Until            time.Time
	TimeField               TimeField
	AllEvents, AllowPartial bool
	ChannelStarts           map[string]int64
}
