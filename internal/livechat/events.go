package livechat

import (
	"maps"
	"strings"
	"time"

	"github.com/worxbend/twi/internal/twitch"
)

func stateFromConnectionEvent(event twitch.ConnectionEvent) ConnectionState {
	at := event.At
	if at.IsZero() {
		at = time.Now()
	}
	switch event.Type {
	case twitch.ConnectionEventConnect:
		return ConnectionState{
			Status: ConnectionConnected,
			Detail: "joined Twitch IRC",
			At:     at,
		}
	case twitch.ConnectionEventReconnect:
		return ConnectionState{
			Status: ConnectionReconnecting,
			Detail: detailOrFallback(event.Reason, "Twitch requested reconnect"),
			At:     at,
		}
	case twitch.ConnectionEventDisconnect:
		state := ConnectionState{
			Status: ConnectionDisconnected,
			Detail: "Twitch IRC disconnected",
			Err:    credentialSafeError(event.Err),
			At:     at,
		}
		if event.Err != nil {
			state.Status = ConnectionFailed
			state.Detail = SafeDetail(event.Err)
		}
		return state
	default:
		return ConnectionState{
			Status: ConnectionDisconnected,
			Detail: "Twitch IRC state changed",
			At:     at,
		}
	}
}

func messageFromNotice(notice twitch.Notice) twitch.ChatMessage {
	text := redactCredentialText(detailOrFallback(notice.Text, "Twitch notice"))
	// ID stays empty on purpose: notice.ID is Twitch's msg-id, which every
	// notice of the same kind shares, and ChatMessage.ID feeds consumers that
	// assume a stable per-message identity -- the row cache would serve a
	// later notice an earlier one's rendered rows. The msg-id remains
	// available under RawTags for the filters that match on it.
	return twitch.ChatMessage{
		Channel:   notice.Channel,
		Timestamp: time.Now(),
		Text:      text,
		Type:      twitch.MessageTypeNotice,
		RawTags:   notice.RawTags,
	}
}

func messageFromUserNotice(notice twitch.UserNotice) twitch.ChatMessage {
	text := strings.TrimSpace(strings.Join(nonEmptyStrings(notice.SystemText, notice.Text), " "))
	if text == "" {
		text = detailOrFallback(notice.MessageID, "Twitch user notice")
	}
	systemEventID := userNoticeSystemEventID(notice)
	return twitch.ChatMessage{
		ID:            notice.ID,
		Channel:       notice.Channel,
		ChannelID:     notice.RoomID,
		Timestamp:     notice.Timestamp,
		AuthorLogin:   notice.AuthorLogin,
		AuthorID:      notice.AuthorID,
		DisplayName:   notice.DisplayName,
		AuthorColor:   notice.AuthorColor,
		Badges:        notice.Badges,
		Provenance:    twitch.Provenance{SourceBadges: notice.SourceBadges},
		Text:          text,
		Fragments:     noticeDisplayFragments(notice.SystemText, notice.Text, notice.Fragments),
		Emotes:        notice.Emotes,
		Type:          twitch.MessageTypeNotice,
		SystemEventID: systemEventID,
		RawTags:       userNoticeRawTags(notice, systemEventID),
	}
}

func userNoticeSystemEventID(notice twitch.UserNotice) string {
	if eventID := strings.TrimSpace(notice.MessageID); eventID != "" {
		return eventID
	}
	return strings.TrimSpace(notice.RawTags["msg-id"])
}

// userNoticeRawTags carries a user notice's IRC tags through for the inspect
// panel, backfilling msg-id when Twitch omitted it.
//
// It used to add two tags of twi's own invention, "twi.kind" and "twi.event".
// Nothing ever read twi.event, and the single reader of twi.kind tested it for
// the value "error" -- which this, its only writer, never set. Inventing
// protocol tags to pass information between twi's own layers also worked
// against the rule stated on every RawTags field in the domain, that they are
// diagnostics only; SystemEventID is the typed field that carries this.
func userNoticeRawTags(notice twitch.UserNotice, systemEventID string) map[string]string {
	var tags map[string]string
	if len(notice.RawTags) > 0 {
		tags = maps.Clone(notice.RawTags)
	}
	if systemEventID == "" {
		return tags
	}
	if tags == nil {
		tags = make(map[string]string, 1)
	}
	if _, ok := tags["msg-id"]; !ok {
		tags["msg-id"] = systemEventID
	}
	return tags
}

// Display prefixes do not mutate observed fragments persisted by the recorder.
func noticeDisplayFragments(systemText, userText string, fragments []twitch.MessageFragment) []twitch.MessageFragment {
	if len(fragments) == 0 {
		return nil
	}
	observed := append([]twitch.MessageFragment(nil), fragments...)
	prefix := strings.TrimSpace(systemText)
	if prefix == "" {
		return observed
	}
	if strings.TrimSpace(userText) != "" {
		prefix += " "
	}
	return append([]twitch.MessageFragment{{Type: twitch.FragmentText, Text: prefix}}, observed...)
}

// nonEmptyStrings returns the values that are not blank, trimmed.
func nonEmptyStrings(values ...string) []string {
	out := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value != "" {
			out = append(out, value)
		}
	}
	return out
}
