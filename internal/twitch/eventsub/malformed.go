package eventsub

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/worxbend/twi/internal/textsafe"
	"github.com/worxbend/twi/internal/twitch"
)

// errMalformedNotification marks a notification payload this adapter cannot
// turn into an event. Every error normalize returns wraps it. It fails that
// one notification, not the session (NET-029): one unexpected field type
// from a Twitch schema change must not disconnect every channel. Protocol
// failures (revocation, an invalid reconnect endpoint, a failed handover,
// a lost channel lease) stay fatal in run.
var errMalformedNotification = errors.New("malformed EventSub notification")

// malformedNoticeID is the Notice.ID of the event that reports a skipped
// notification.
const malformedNoticeID = "eventsub_malformed"

func malformed(detail string) error {
	return fmt.Errorf("%w: %s", errMalformedNotification, detail)
}

// MalformedNotifications counts notifications skipped because their payload
// did not normalize. Each one was also reported as an eventsub_malformed
// notice, unless the event buffer was full and DroppedEvents counted it.
func (c *Client) MalformedNotifications() uint64 { return c.malformed.Load() }

// deliverNotification emits the event for one notification. A malformed one
// is counted and reported as a non-terminal notice instead.
func (c *Client) deliverNotification(frame envelope, emit func(twitch.Event)) {
	event, err := normalize(frame)
	if err != nil {
		c.malformed.Add(1)
		event = twitch.Event{Kind: twitch.EventNotice, Notice: twitch.Notice{
			Channel: c.notificationChannel(frame),
			ID:      malformedNoticeID,
			Text:    textsafe.Display(fmt.Sprintf("Skipped %v (subscription %q)", err, frame.Metadata.Subscription)),
		}}
	}
	emit(event)
}

// notificationChannel returns the configured channel a payload names, so the
// notice reaches that channel's view. A payload that names no configured
// channel, or whose channel field does not decode, yields "".
func (c *Client) notificationChannel(frame envelope) string {
	var scope struct {
		Login string `json:"broadcaster_user_login"`
	}
	if json.Unmarshal(frame.Payload.Event, &scope) != nil || scope.Login == "" {
		return ""
	}
	for _, channel := range c.config.Channels {
		if twitch.ChannelKey(channel.Login) == twitch.ChannelKey(scope.Login) {
			return channel.Login
		}
	}
	return ""
}
