package render

import (
	"strings"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/display"
	"github.com/worxbend/twi/internal/theme"
	"github.com/worxbend/twi/internal/twitch"
)

func TestRowsStyleFromCallerTokens(t *testing.T) {
	opts := DefaultOptions(80)
	opts.Tokens = theme.For(opts.Palette)
	opts.Tokens.Text = "#123456"

	if got := bodyForeground(t, Rows(stylesTestMessage(), opts)); got != "#123456" {
		t.Fatalf("body foreground = %q, want the caller's Text token %q", got, "#123456")
	}
}

// TestRowsStyleFollowsPaletteChanges guards the remembered stylesheet: a
// palette change, and a change back, must never reuse another theme's styles.
// Body text is the text token. A foreground that already clears stays; one
// that misses 4.5:1 is replaced.
func TestRowsStyleFollowsPaletteChanges(t *testing.T) {
	light := theme.DefaultPalette()
	light.Foreground = "#111111"
	dark := theme.DefaultPalette()
	dark.Foreground = "#eeeeee"

	for _, palette := range []theme.Palette{light, dark, light} {
		opts := DefaultOptions(80)
		opts.Palette = palette
		want := theme.For(palette).Text
		if got := bodyForeground(t, Rows(stylesTestMessage(), opts)); got != want {
			t.Fatalf("body foreground = %q, want text token %q", got, want)
		}
	}
}

// TestMutedInformationUsesMutedText pins the four information roles that
// used to draw the raw muted color: timestamp, deleted, reply, and author
// meta. Nord's muted color misses 4.5:1, so a stylesheet that still uses
// Muted fails this.
func TestMutedInformationUsesMutedText(t *testing.T) {
	palette, ok := theme.ResolvePalette("nord", theme.Palette{})
	if !ok {
		t.Fatal("nord preset missing")
	}
	tokens := theme.For(palette)
	if tokens.MutedText == tokens.Muted {
		t.Fatal("nord fixture no longer separates MutedText from Muted")
	}

	now := time.Date(2026, 7, 1, 20, 0, 0, 0, time.UTC)
	base := twitch.ChatMessage{
		Timestamp:   now,
		DisplayName: "alice",
		Type:        twitch.MessageTypeChat,
		Text:        "hello",
	}
	deleted := base
	deleted.Deleted = true
	reply := base
	reply.Reply = &twitch.Reply{ParentAuthor: "bob", ParentText: "hi"}

	opts := DefaultOptions(80)
	opts.Palette = palette
	opts.Layout = display.LayoutGrouped
	opts.Meta = AuthorMeta{Role: "mod", Now: now}

	checks := []struct {
		name string
		msg  twitch.ChatMessage
		kind FragmentKind
		text string
	}{
		{name: "timestamp", msg: base, kind: FragmentTimestamp},
		{name: "deleted", msg: deleted, kind: FragmentDeleted},
		{name: "reply", msg: reply, kind: FragmentReply},
		{name: "meta", msg: base, kind: FragmentText, text: "mod"},
	}
	for _, check := range checks {
		t.Run(check.name, func(t *testing.T) {
			got := styledFragmentForeground(t, Rows(check.msg, opts), check.kind, check.text)
			if got != tokens.MutedText {
				t.Fatalf("foreground = %q, want MutedText %q (Muted is %q)", got, tokens.MutedText, tokens.Muted)
			}
		})
	}
}

func styledFragmentForeground(t *testing.T, rows []Row, kind FragmentKind, text string) string {
	t.Helper()
	for _, row := range rows {
		for _, fragment := range row.Fragments {
			if fragment.Kind != kind {
				continue
			}
			if text != "" && !strings.Contains(fragment.Text, text) {
				continue
			}
			if fragment.Style.Foreground != "" {
				return fragment.Style.Foreground
			}
		}
	}
	t.Fatalf("no %s fragment containing %q", kind, text)
	return ""
}

// TestSemanticMessageColorsUseTokens pins UI-013 on a preset whose raw
// Success and Warning miss 4.5:1. Highlighted emotes use the chip pair.
// Notices, bits, the first-message mark, and an emote with the chip off use
// the page text tokens. Emoji keep a separate wash.
func TestSemanticMessageColorsUseTokens(t *testing.T) {
	palette, ok := theme.ResolvePalette("catppuccin-latte", theme.Palette{})
	if !ok {
		t.Fatal("catppuccin-latte preset missing")
	}
	tokens := theme.For(palette)
	if tokens.SuccessText == tokens.Success || tokens.WarningText == tokens.Warning || tokens.EmoteOnChip == tokens.Success {
		t.Fatal("catppuccin-latte no longer separates the message text tokens from the raw hues")
	}

	opts := DefaultOptions(80)
	opts.Palette = palette
	opts.HighlightEmotes = true
	emote := styledFragment(t, Rows(emoteMessage(), opts), FragmentEmoteFallback, "")
	if emote.Foreground != tokens.EmoteOnChip || emote.Background != tokens.EmoteChip {
		t.Fatalf("highlighted emote style = %#v, want fg %q bg %q", emote, tokens.EmoteOnChip, tokens.EmoteChip)
	}
	emoji := styledFragment(t, Rows(emojiMessage(), opts), FragmentEmojiFallback, "")
	if emoji.Background != tokens.EmojiChip || emoji.Background == tokens.EmoteChip {
		t.Fatalf("emoji background = %q, want EmojiChip %q distinct from EmoteChip", emoji.Background, tokens.EmojiChip)
	}
	notice := styledFragment(t, Rows(noticeMessage(), opts), FragmentNotice, "")
	if notice.Foreground != tokens.WarningText {
		t.Fatalf("notice foreground = %q, want WarningText %q", notice.Foreground, tokens.WarningText)
	}
	bits := styledFragment(t, Rows(bitsMessage(), opts), FragmentText, "cheer100")
	if bits.Foreground != tokens.WarningText {
		t.Fatalf("bits foreground = %q, want WarningText %q", bits.Foreground, tokens.WarningText)
	}
	first := styledFragment(t, Rows(firstMessage(), opts), FragmentFirstMessage, "")
	if first.Foreground != tokens.SuccessText {
		t.Fatalf("first-message foreground = %q, want SuccessText %q", first.Foreground, tokens.SuccessText)
	}

	opts.HighlightEmotes = false
	plain := styledFragment(t, Rows(emoteMessage(), opts), FragmentEmoteFallback, "")
	if plain.Foreground != tokens.SuccessText || plain.Background != "" {
		t.Fatalf("emote without a chip = %#v, want fg %q and no background", plain, tokens.SuccessText)
	}
}

func emoteMessage() twitch.ChatMessage {
	return twitch.ChatMessage{
		DisplayName: "alice",
		Type:        twitch.MessageTypeChat,
		Fragments: []twitch.MessageFragment{
			{Type: twitch.FragmentEmote, Text: "Kappa", Ref: twitch.AssetRef{Kind: "twitch_emote", ID: "25"}},
		},
	}
}

func emojiMessage() twitch.ChatMessage {
	return twitch.ChatMessage{
		DisplayName: "alice",
		Type:        twitch.MessageTypeChat,
		Text:        "😀",
		Fragments: []twitch.MessageFragment{
			{Type: twitch.FragmentEmoji, Text: "😀"},
		},
	}
}

func noticeMessage() twitch.ChatMessage {
	return twitch.ChatMessage{Type: twitch.MessageTypeNotice, Text: "hello"}
}

func bitsMessage() twitch.ChatMessage {
	return twitch.ChatMessage{
		DisplayName: "alice",
		Type:        twitch.MessageTypeChat,
		Fragments: []twitch.MessageFragment{
			{Type: twitch.FragmentBits, Text: "cheer100", Bits: 100},
		},
	}
}

func firstMessage() twitch.ChatMessage {
	return twitch.ChatMessage{
		DisplayName:  "alice",
		Type:         twitch.MessageTypeChat,
		Text:         "hi",
		FirstMessage: true,
	}
}

func styledFragment(t *testing.T, rows []Row, kind FragmentKind, text string) FragmentStyle {
	t.Helper()
	for _, row := range rows {
		for _, fragment := range row.Fragments {
			if fragment.Kind != kind {
				continue
			}
			if text != "" && !strings.Contains(fragment.Text, text) {
				continue
			}
			return fragment.Style
		}
	}
	t.Fatalf("no %s fragment containing %q", kind, text)
	return FragmentStyle{}
}

func stylesTestMessage() twitch.ChatMessage {
	return twitch.ChatMessage{AuthorLogin: "viewer", Type: twitch.MessageTypeChat, Text: "hello"}
}

func bodyForeground(t *testing.T, rows []Row) string {
	t.Helper()
	for _, row := range rows {
		for _, fragment := range row.Fragments {
			if strings.HasSuffix(fragment.Text, "hello") {
				return fragment.Style.Foreground
			}
		}
	}
	t.Fatalf("no body fragment in %#v", rows)
	return ""
}
