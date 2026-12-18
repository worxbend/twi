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
// confirms that Twitch accepted it. An invalid reply id, an action whose text
// is a single cluster longer than the wire allows, or a full outbound queue
// (twitch.ErrSendQueueFull) returns an error and leaves the session up.
func (c *Client) Send(ctx context.Context, message twitch.OutboundMessage) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	channel, err := validateWireChannel(message.Channel)
	replyTo := strings.TrimSpace(message.ReplyToMessageID)
	c.logger.Log(ctx, "twitch.irc.send",
		slog.String("channel", channel),
		slog.String("reply_to_message_id", replyTo),
		slog.Bool("action", message.Action),
		slog.Int("text_length", len([]rune(message.Text))),
	)
	if err != nil {
		return err
	}
	wire := strings.TrimSpace(sanitizeText(strings.TrimSpace(message.Text)))
	if wire == "" {
		return errors.New("message text cannot be empty")
	}
	if err := validateReplyParentID(replyTo); err != nil {
		return err
	}
	if err := c.requireConnected(); err != nil {
		return err
	}
	if message.Action {
		// Sanitize first, so a pasted CTCP delimiter in the user's text is
		// dropped with the other controls; then wrap. Truncating here keeps
		// the closing delimiter the wrapper just added.
		wire = truncateChatMessage(actionWireText(wire))
		if actionBody(wire) == "" {
			// The text is a single cluster longer than the wire allows,
			// and the cut dropped it whole: the bare wrapper would go
			// out as an empty "/me" while Send reported success.
			return errors.New("action text is too long to shorten without splitting a character")
		}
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

// actionBody is the text an action wire line carries inside its wrapper. A
// cluster of combining marks can absorb the space after ACTION, so when the
// cut drops that cluster the line is "\x01ACTION\x01" with no space.
func actionBody(wire string) string {
	body := strings.TrimPrefix(wire, string(ctcpDelimiter)+"ACTION")
	return strings.TrimSpace(strings.TrimSuffix(body, string(ctcpDelimiter)))
}

// requireConnected refuses a send on a session that is not registered.
//
// Without a check, Send returned nil while the line sat in a buffer on a dead
// socket and never reached Twitch. This early check spares the permit and
// duplicate guard; the session's own check under its lock (offerRegistered)
// is what closes the window where the session ends after this one.
func (s *connectionState) requireConnected() error {
	if s.connected.Load() {
		return nil
	}
	return twitch.ErrNotConnected
}

func (c *Client) reserveSend(ctx context.Context, channel string) error {
	var err error
	if c.ports.reservePermit != nil {
		err = c.ports.reservePermit(ctx, strings.ToLower(c.username), channel)
	} else {
		err = c.ports.quota.AcquireForRole(ctx, sendquota.Permit{Account: strings.ToLower(c.username), Channel: channel, Role: c.roles.forChannel(channel), Policy: sendquota.FailFast})
	}
	return rateLimitError(err)
}

// rateLimitError maps a refused permit to twitch.ErrRateLimited, naming the
// limit that bound when the permit says which. Other errors pass through.
func rateLimitError(err error) error {
	if limit, ok := errors.AsType[*sendquota.LimitError](err); ok {
		return twitch.NewSafeError("sending too fast for the "+limit.Detail(), twitch.ErrRateLimited)
	}
	if errors.Is(err, sendquota.ErrLimited) {
		return twitch.ErrRateLimited
	}
	return err
}
