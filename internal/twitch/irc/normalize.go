package irc

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	gempir "github.com/gempir/go-twitch-irc/v4"

	"github.com/worxbend/twi/internal/textsafe"
	"github.com/worxbend/twi/internal/twitch"
)

const twitchEmoteStaticURLTemplate = "https://static-cdn.jtvnw.net/emoticons/v2/%s/static/light/2.0"

// normalizeMessage converts a go-twitch-irc callback payload into the
// internal event model used by the rest of twi. The Client's registered
// handlers call the per-type normalizers directly with the injected clock;
// this dispatch helper (with its time.Now()) exists for the wire-level tests.
func normalizeMessage(message gempir.Message) twitch.Event {
	switch message := message.(type) {
	case *gempir.PrivateMessage:
		return NormalizePrivateMessage(*message)
	case *gempir.NoticeMessage:
		return NormalizeNoticeMessage(*message)
	case *gempir.UserNoticeMessage:
		return NormalizeUserNoticeMessage(*message)
	case *gempir.RoomStateMessage:
		return NormalizeRoomStateMessage(*message)
	case *gempir.ClearChatMessage:
		return NormalizeClearChatMessage(*message)
	case *gempir.ClearMessage:
		return NormalizeClearMessage(*message)
	case *gempir.UserStateMessage:
		return NormalizeUserStateMessage(*message)
	case *gempir.UserJoinMessage:
		return NormalizeUserJoinMessage(*message, time.Now())
	case *gempir.UserPartMessage:
		return NormalizeUserPartMessage(*message, time.Now())
	case *gempir.ReconnectMessage:
		return NormalizeReconnectMessage(*message, time.Now())
	case *gempir.RawMessage:
		return NormalizeRawMessage(*message)
	default:
		return twitch.Event{Kind: twitch.EventRaw}
	}
}

func NormalizeClearChatMessage(message gempir.ClearChatMessage) twitch.Event {
	eventType := twitch.ModerationChatCleared
	if message.TargetUsername != "" {
		eventType = twitch.ModerationUserBanned
	}
	if message.BanDuration > 0 {
		eventType = twitch.ModerationUserTimedOut
	}

	return twitch.Event{
		Kind: twitch.EventModeration,
		Moderation: twitch.ModerationEvent{
			Type:         eventType,
			Channel:      message.Channel,
			RoomID:       message.RoomID,
			Timestamp:    message.Time,
			TargetUserID: message.TargetUserID,
			TargetLogin:  textsafe.Display(message.TargetUsername),
			BanDuration:  time.Duration(message.BanDuration) * time.Second,
			Text:         textsafe.Display(message.Message),
			RawTags:      cloneStringMap(message.Tags),
		},
	}
}

func NormalizeClearMessage(message gempir.ClearMessage) twitch.Event {
	return twitch.Event{
		Kind: twitch.EventModeration,
		Moderation: twitch.ModerationEvent{
			Type:            twitch.ModerationMessageDeleted,
			Channel:         message.Channel,
			TargetLogin:     textsafe.Display(message.Login),
			TargetMessageID: message.TargetMsgID,
			Text:            textsafe.Display(message.Message),
			RawTags:         cloneStringMap(message.Tags),
		},
	}
}

func normalizeBadges(in map[string]int, tags map[string]string) []twitch.Badge {
	info := parseBadgeInfo(tags["badge-info"])
	if rawBadges := tags["badges"]; rawBadges != "" {
		return parseBadges(rawBadges, info)
	}
	if len(in) == 0 {
		return nil
	}

	badges := make([]twitch.Badge, 0, len(in))
	for _, key := range slices.Sorted(maps.Keys(in)) {
		badges = append(badges, twitch.Badge{
			SetID: textsafe.Display(key),
			ID:    strconv.Itoa(in[key]),
			Info:  textsafe.Display(info[key]),
		})
	}
	return badges
}

func userLogin(user gempir.User, tags map[string]string) string {
	if tags["login"] != "" {
		return textsafe.Display(tags["login"])
	}
	return textsafe.Display(user.Name)
}

func parseBadges(raw string, info map[string]string) []twitch.Badge {
	if raw == "" {
		return nil
	}

	var badges []twitch.Badge
	for _, rawBadge := range strings.Split(raw, ",") {
		setID, id, ok := strings.Cut(rawBadge, "/")
		if !ok || setID == "" {
			continue
		}
		badges = append(badges, twitch.Badge{
			SetID: textsafe.Display(setID),
			ID:    textsafe.Display(id),
			Info:  textsafe.Display(info[setID]),
		})
	}
	return badges
}

func normalizeEmotes(in []*gempir.Emote) []twitch.Emote {
	var out []twitch.Emote
	for _, emote := range in {
		if emote == nil {
			continue
		}
		for _, position := range emote.Positions {
			out = append(out, twitch.Emote{
				ID:    emote.ID,
				Name:  textsafe.Display(emote.Name),
				Start: position.Start,
				End:   position.End,
				Ref:   twitchEmoteAssetRef(emote.ID),
			})
		}
	}
	slices.SortStableFunc(out, func(a, b twitch.Emote) int {
		if a.Start != b.Start {
			return cmp.Compare(a.Start, b.Start)
		}
		return cmp.Compare(a.End, b.End)
	})
	return out
}

// normalizeMessageFragments cuts fragments from raw text and sanitizes each
// one after cutting: Twitch emote indices are code-point offsets into raw text.
func normalizeMessageFragments(raw string, emotes []twitch.Emote) []twitch.MessageFragment {
	if raw == "" {
		return nil
	}
	if len(emotes) == 0 {
		return splitMentionFragments(raw)
	}

	runes := []rune(raw)
	var fragments []twitch.MessageFragment
	next := 0
	for _, emote := range emotes {
		if emote.Start < next || emote.End < emote.Start || emote.End >= len(runes) {
			continue
		}
		if emote.Start > next {
			fragments = append(fragments, splitMentionFragments(string(runes[next:emote.Start]))...)
		}

		emoteText := emote.Name
		if emoteText == "" {
			emoteText = textsafe.Display(string(runes[emote.Start : emote.End+1]))
		}
		fragments = append(fragments, twitch.MessageFragment{
			Type: twitch.FragmentEmote,
			Text: emoteText,
			Ref:  twitchEmoteAssetRef(emote.ID),
		})
		next = emote.End + 1
	}
	if next < len(runes) {
		fragments = append(fragments, splitMentionFragments(string(runes[next:]))...)
	}
	return coalesceMessageFragments(fragments)
}

func twitchEmoteAssetRef(id string) twitch.AssetRef {
	id = strings.TrimSpace(id)
	ref := twitch.AssetRef{Kind: "twitch_emote", ID: id}
	if id != "" {
		ref.URL = fmt.Sprintf(twitchEmoteStaticURLTemplate, id)
	}
	return ref
}

// splitMentionFragments sanitizes raw, then finds mentions in what is shown.
func splitMentionFragments(raw string) []twitch.MessageFragment {
	runes := []rune(textsafe.Display(raw))
	if len(runes) == 0 {
		return nil
	}
	var fragments []twitch.MessageFragment
	start := 0
	for i := 0; i < len(runes); {
		if runes[i] != '@' || i+1 >= len(runes) || !isMentionRune(runes[i+1]) {
			i++
			continue
		}
		if i > start {
			fragments = append(fragments, twitch.MessageFragment{Type: twitch.FragmentText, Text: string(runes[start:i])})
		}
		end := i + 2
		for end < len(runes) && isMentionRune(runes[end]) {
			end++
		}
		fragments = append(fragments, twitch.MessageFragment{Type: twitch.FragmentMention, Text: string(runes[i:end])})
		i = end
		start = end
	}
	if start < len(runes) {
		fragments = append(fragments, twitch.MessageFragment{Type: twitch.FragmentText, Text: string(runes[start:])})
	}
	return fragments
}

func isMentionRune(r rune) bool {
	return twitch.IsLoginRune(r)
}

func coalesceMessageFragments(in []twitch.MessageFragment) []twitch.MessageFragment {
	if len(in) < 2 {
		return in
	}

	out := make([]twitch.MessageFragment, 0, len(in))
	for _, fragment := range in {
		if fragment.Text == "" && fragment.Ref.ID == "" {
			continue
		}
		last := len(out) - 1
		if last < 0 {
			out = append(out, fragment)
			continue
		}
		prev := out[last]
		bothText := prev.Type == twitch.FragmentText && fragment.Type == twitch.FragmentText
		bothRefFree := prev.Ref == (twitch.AssetRef{}) && fragment.Ref == (twitch.AssetRef{})
		if bothText && bothRefFree {
			out[last].Text += fragment.Text
			continue
		}
		out = append(out, fragment)
	}
	return out
}

func parseBadgeInfo(raw string) map[string]string {
	if raw == "" {
		return nil
	}
	info := make(map[string]string)
	for _, badge := range strings.Split(raw, ",") {
		key, value, ok := strings.Cut(badge, "/")
		if !ok || key == "" {
			continue
		}
		info[key] = value
	}
	return info
}

func cloneStringMap(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	for key, value := range in {
		out[key] = value
	}
	return out
}

func cloneIntMap(in map[string]int) map[string]int {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]int, len(in))
	for key, value := range in {
		out[key] = value
	}
	return out
}

func cloneStringSlice(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := make([]string, len(in))
	copy(out, in)
	return out
}
