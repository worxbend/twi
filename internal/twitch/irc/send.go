package irc

import (
	"context"
	"errors"
	"log/slog"
	"strings"

	"github.com/worxbend/twi/internal/sendquota"
	"github.com/worxbend/twi/internal/twitch"
)

// Send puts one message on the wire, framing and sanitizing it first.
//
// This is where a "/me" becomes CTCP ACTION. Doing it here rather than in the
// caller is what lets sanitizeText and truncateChatMessage below reason about
// a complete wire message: truncation has to know the closing delimiter is
// there so it does not cut it off, and it can only know that if the same layer
// put it there.
//
// A nil error means the line was queued on a registered session. IRC never
// confirms that Twitch accepted it. An invalid reply id or a full outbound
// queue (twitch.ErrSendQueueFull) returns an error and leaves the session up.
func (c *Client) Send(ctx context.Context, message twitch.OutboundMessage) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	channel := normalizeChannel(message.Channel)
	replyTo := strings.TrimSpace(message.ReplyToMessageID)
	c.logger.Log(ctx, "twitch.irc.send",
		slog.String("channel", channel),
		slog.String("reply_to_message_id", replyTo),
		slog.Bool("action", message.Action),
		slog.Int("text_length", len([]rune(message.Text))),
	)
	if channel == "" {
		return errMissingChannel
	}
	text := strings.TrimSpace(message.Text)
	if text == "" {
		return errors.New("message text cannot be empty")
	}
	if err := validateReplyParentID(replyTo); err != nil {
		return err
	}
	if err := c.requireConnected(); err != nil {
		return err
	}
	wire := sanitizeText(text)
	if message.Action {
		// Sanitize first, so a pasted CTCP delimiter in the user's text is
		// dropped with the other controls; then wrap. Truncating here keeps
		// the closing delimiter the wrapper just added.
		wire = truncateChatMessage(actionWireText(wire))
	}

	// Replies count against the same allowance, but a reply to a different
	// message is not a duplicate even with identical text, so the parent ID
	// is part of the key.
	destination := channel
	if replyTo != "" {
		destination = channel + "\x00" + replyTo
	}
	if err := c.duplicates.check(destination, wire); err != nil {
		return err
	}
	if err := c.reserveSend(ctx, channel); err != nil {
		return err
	}
	if err := c.queueLine(channel, replyTo, wire); err != nil {
		return err
	}
	// Commit last: a send refused by the permit or a full queue never went
	// out, so its retry must not be rejected as a duplicate.
	c.duplicates.commit(destination, wire)
	return nil
}

// queueLine hands the line to the session as a reply when replyTo is set.
func (c *Client) queueLine(channel, replyTo, wire string) error {
	if replyTo == "" {
		return c.currentClient().Say(channel, wire)
	}
	return c.currentClient().Reply(channel, replyTo, wire)
}

// actionWireText wraps text as a CTCP ACTION, which is how "/me" reaches
// Twitch. The delimiters are the one C0 control that is meaningful in a chat
// message, which is why sanitizeText lets them through.
func actionWireText(text string) string {
	return string(ctcpDelimiter) + "ACTION " + strings.TrimSpace(text) + string(ctcpDelimiter)
}

// requireConnected refuses a send on a session that is not registered.
//
// The session's Say and Reply queue a line onto an internal channel whether
// or not a connection exists. Without this check,
// Send always returned nil, so the composer reported a message as accepted
// while it was written into a buffer on a dead socket and never reached
// Twitch. Reporting success for something that did not happen is worse than
// reporting the failure.
func (c *Client) requireConnected() error {
	if c.connected.Load() {
		return nil
	}
	return twitch.ErrNotConnected
}

func (c *Client) reserveSend(ctx context.Context, channel string) error {
	var err error
	if c.reservePermit != nil {
		err = c.reservePermit(ctx, strings.ToLower(c.username), channel)
	} else {
		err = sendquota.AcquireForRole(ctx, strings.ToLower(c.username), channel, c.roleForChannel(channel), true, 0)
	}
	if errors.Is(err, sendquota.ErrLimited) {
		return twitch.ErrRateLimited
	}
	return err
}
