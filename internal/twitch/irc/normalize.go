package irc

import (
	"cmp"
	"fmt"
	"slices"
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
