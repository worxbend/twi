package irc

import (
	"strconv"
	"strings"

	gempir "github.com/gempir/go-twitch-irc/v4"

	"github.com/worxbend/twi/internal/textsafe"
	"github.com/worxbend/twi/internal/twitch"
)

func NormalizePrivateMessage(message gempir.PrivateMessage) twitch.Event {
	return twitch.Event{Kind: twitch.EventMessage, Message: normalizeChatMessage(message)}
}

func NormalizeUserNoticeMessage(message gempir.UserNoticeMessage) twitch.Event {
	emotes := normalizeEmotes(message.Emotes)
	return twitch.Event{
		Kind: twitch.EventUserNotice,
		UserNotice: twitch.UserNotice{
			ID:          message.ID,
			Channel:     message.Channel,
			RoomID:      message.RoomID,
			Timestamp:   message.Time,
			AuthorLogin: userLogin(message.User, message.Tags),
			AuthorID:    message.User.ID,
			DisplayName: textsafe.Display(message.User.DisplayName),
			AuthorColor: message.User.Color,
			Badges:      normalizeBadges(message.User.Badges, message.Tags),
			Text:        textsafe.Display(message.Message),
			SystemText:  textsafe.Display(message.SystemMsg),
			MessageID:   message.MsgID,
			Params:      sanitizeDisplayParams(message.MsgParams),
			Emotes:      emotes,
			Fragments:   normalizeMessageFragments(message.Message, emotes),
			RawTags:     cloneNonEmpty(message.Tags),
		},
	}
}

func sanitizeDisplayParams(params map[string]string) map[string]string {
	if len(params) == 0 {
		return nil
	}
	clean := make(map[string]string, len(params))
	for key, value := range params {
		clean[key] = textsafe.Display(value)
	}
	return clean
}

// normalizeChatMessage builds the internal message from a PRIVMSG.
//
// Everything that will be drawn goes through textsafe.Display on the way in.
// A chat message is attacker-controlled text that lands in every viewer's
// terminal with no interaction at all, so an ESC sequence pasted into chat
// would otherwise be executed rather than shown. Fragments are cut from the
// raw text and sanitized afterwards; see normalizeMessageFragments.
// It takes the whole message rather than ten positional arguments. Three of
// those were adjacent bare strings -- id, channel, channelID -- so transposing
// two of them type-checked and silently filed every message under a room ID,
// in the one function that is this package's sanitization boundary. The
// signature already accepted gempir.User, []*gempir.Emote and *gempir.Reply,
// so taking the message it came from adds no coupling that was not there.
func normalizeChatMessage(message gempir.PrivateMessage) twitch.ChatMessage {
	emotes := normalizeEmotes(message.Emotes)
	user := message.User
	tags := message.Tags
	messageType := twitch.MessageTypeChat
	if message.Action {
		messageType = twitch.MessageTypeAction
	}

	return twitch.ChatMessage{
		ID:           message.ID,
		Channel:      message.Channel,
		ChannelID:    message.RoomID,
		Timestamp:    message.Time,
		AuthorLogin:  textsafe.Display(user.Name),
		AuthorID:     user.ID,
		DisplayName:  textsafe.Display(user.DisplayName),
		AuthorColor:  user.Color,
		Badges:       normalizeBadges(user.Badges, tags),
		Text:         textsafe.Display(message.Message),
		Fragments:    normalizeMessageFragments(message.Message, emotes),
		Emotes:       emotes,
		Reply:        normalizeReply(message.Reply),
		Type:         messageType,
		Bits:         parseBitsTag(tags),
		FirstMessage: parseFirstMessageTag(tags),
		RawTags:      cloneNonEmpty(tags),
	}
}

// parseFirstMessageTag reads Twitch's "first-msg" tag, set to 1 on a
// chatter's first ever message in the channel. Anything other than "1" -- a
// missing tag, "0", or a value Twitch changes later -- means "not first",
// which is the safe default: over-highlighting regulars is worse than missing
// the occasional newcomer.
func parseFirstMessageTag(tags map[string]string) bool {
	return strings.TrimSpace(tags["first-msg"]) == "1"
}

// parseBitsTag reads a PRIVMSG's "bits" tag, present only on cheer messages.
// A missing or malformed tag is treated as 0 bits, not an error - Twitch's
// own clients handle it the same way.
func parseBitsTag(tags map[string]string) int {
	raw := strings.TrimSpace(tags["bits"])
	if raw == "" {
		return 0
	}
	bits, err := strconv.Atoi(raw)
	if err != nil || bits < 0 {
		return 0
	}
	return bits
}

func normalizeReply(reply *gempir.Reply) *twitch.Reply {
	if reply == nil {
		return nil
	}
	return &twitch.Reply{
		ParentMessageID: reply.ParentMsgID,
		ParentAuthorID:  reply.ParentUserID,
		ParentLogin:     textsafe.Display(reply.ParentUserLogin),
		ParentAuthor:    textsafe.Display(reply.ParentDisplayName),
		ParentText:      textsafe.Display(reply.ParentMsgBody),
	}
}
