package irc

import (
	"cmp"
	"slices"
	"strings"
	"unicode/utf8"

	gempir "github.com/gempir/go-twitch-irc/v4"

	"github.com/worxbend/twi/internal/textsafe"
	"github.com/worxbend/twi/internal/twitch"
)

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
				Ref:   twitch.EmoteAssetRef(emote.ID),
			})
		}
	}
	slices.SortStableFunc(out, func(a, b twitch.Emote) int {
		return cmp.Or(cmp.Compare(a.Start, b.Start), cmp.Compare(a.End, b.End))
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
			Ref:  twitch.EmoteAssetRef(emote.ID),
		})
		next = emote.End + 1
	}
	if next < len(runes) {
		fragments = append(fragments, splitMentionFragments(string(runes[next:]))...)
	}
	return coalesceMessageFragments(fragments)
}

// splitMentionFragments sanitizes raw, then finds mentions in what is shown.
// textsafe.Display returns valid UTF-8, so the scan walks bytes and slices
// fragments out of the sanitized text instead of copying it to runes. Text
// with no '@' is one fragment.
func splitMentionFragments(raw string) []twitch.MessageFragment {
	text := textsafe.Display(raw)
	if text == "" {
		return nil
	}
	if strings.IndexByte(text, '@') < 0 {
		return []twitch.MessageFragment{{Type: twitch.FragmentText, Text: text}}
	}
	var fragments []twitch.MessageFragment
	start := 0
	for i := 0; i < len(text); {
		at := strings.IndexByte(text[i:], '@')
		if at < 0 {
			break
		}
		i += at
		end := mentionEnd(text, i+1)
		if end == i+1 {
			i++
			continue
		}
		if i > start {
			fragments = append(fragments, twitch.MessageFragment{Type: twitch.FragmentText, Text: text[start:i]})
		}
		fragments = append(fragments, twitch.MessageFragment{Type: twitch.FragmentMention, Text: text[i:end]})
		i = end
		start = end
	}
	if start < len(text) {
		fragments = append(fragments, twitch.MessageFragment{Type: twitch.FragmentText, Text: text[start:]})
	}
	return fragments
}

// mentionEnd is the byte offset after the mention runes of text that start
// at from, or from itself when the rune there cannot be part of a login.
func mentionEnd(text string, from int) int {
	for from < len(text) {
		r, size := utf8.DecodeRuneInString(text[from:])
		if !twitch.IsMentionRune(r) {
			break
		}
		from += size
	}
	return from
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
