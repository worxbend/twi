package render

import (
	"strings"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/theme"
	"github.com/worxbend/twi/internal/twitch"
)

// renderedFragmentKinds is every fragment kind Rows can emit. The contrast
// fixture has to draw each one, so a new kind fails here until it is checked.
var renderedFragmentKinds = []FragmentKind{
	FragmentAvatar,
	FragmentTimestamp,
	FragmentBadge,
	FragmentUsername,
	FragmentText,
	FragmentMention,
	FragmentReply,
	FragmentNotice,
	FragmentAction,
	FragmentDeleted,
	FragmentEmojiFallback,
	FragmentEmoteFallback,
	FragmentFirstMessage,
}

// TestEveryRenderedPairIsReadable checks the colors Rows actually emits.
// A fragment with its own background is measured on that background. Other
// text is measured on the page background and the surface, the two fills a
// chat row is drawn on. Whitespace padding carries no color of its own.
func TestEveryRenderedPairIsReadable(t *testing.T) {
	messages := contrastMessages()
	if missing := missingFragmentKinds(messages, contrastOptions(theme.DefaultPalette())); len(missing) > 0 {
		t.Fatalf("fixture missing fragment kinds: %s", strings.Join(missing, ", "))
	}
	for _, name := range theme.PresetNames() {
		t.Run(name, func(t *testing.T) {
			palette := theme.Presets()[name]
			assertRenderedContrast(t, messages, contrastOptions(palette), palette)
		})
	}
}

func contrastOptions(palette theme.Palette) Options {
	opts := DefaultOptions(80)
	opts.Palette = palette
	opts.Assets = FallbackAssetOptions()
	opts.HighlightEmotes = true
	opts.Meta.Now = time.Date(2026, 7, 1, 20, 0, 0, 0, time.UTC)
	return opts
}

func contrastMessages() []twitch.ChatMessage {
	now := time.Date(2026, 7, 1, 20, 0, 0, 0, time.UTC)
	chat := twitch.ChatMessage{
		Timestamp:    now,
		AuthorID:     "42",
		AuthorLogin:  "alice",
		DisplayName:  "alice",
		Type:         twitch.MessageTypeChat,
		FirstMessage: true,
		Badges: []twitch.Badge{
			{SetID: "broadcaster", ID: "1"},
			{SetID: "moderator", ID: "1"},
			{SetID: "vip", ID: "1"},
			{SetID: "subscriber", ID: "1"},
			{SetID: "partner", ID: "1"},
		},
		Reply: &twitch.Reply{ParentAuthor: "bob", ParentText: "hi"},
		Fragments: []twitch.MessageFragment{
			{Type: twitch.FragmentText, Text: "hello "},
			{Type: twitch.FragmentMention, Text: "@bob"},
			{Type: twitch.FragmentText, Text: " "},
			{Type: twitch.FragmentEmote, Text: "Kappa", Ref: twitch.AssetRef{Kind: "twitch_emote", ID: "25"}},
			{Type: twitch.FragmentEmoji, Text: "😀"},
			{Type: twitch.FragmentBits, Text: "cheer100", Bits: 100},
		},
	}
	action := chat
	action.FirstMessage = false
	action.Badges = nil
	action.Reply = nil
	action.Fragments = nil
	action.Type = twitch.MessageTypeAction
	action.Text = "waves"
	notice := twitch.ChatMessage{Timestamp: now, Type: twitch.MessageTypeNotice, Text: "maintenance"}
	deleted := chat
	deleted.FirstMessage = false
	deleted.Reply = nil
	deleted.Fragments = nil
	deleted.Deleted = true
	deleted.Text = "removed"
	return []twitch.ChatMessage{chat, action, notice, deleted}
}

func missingFragmentKinds(messages []twitch.ChatMessage, opts Options) []string {
	seen := map[FragmentKind]bool{}
	for _, message := range messages {
		for _, row := range Rows(message, opts) {
			for _, fragment := range row.Fragments {
				if strings.TrimSpace(fragment.Text) == "" {
					continue
				}
				seen[fragment.Kind] = true
			}
		}
	}
	var missing []string
	for _, kind := range renderedFragmentKinds {
		if !seen[kind] {
			missing = append(missing, string(kind))
		}
	}
	return missing
}

func assertRenderedContrast(t *testing.T, messages []twitch.ChatMessage, opts Options, palette theme.Palette) {
	t.Helper()
	for _, message := range messages {
		for _, row := range Rows(message, opts) {
			for _, fragment := range row.Fragments {
				assertFragmentContrast(t, fragment, palette)
			}
		}
	}
}

func assertFragmentContrast(t *testing.T, fragment Fragment, palette theme.Palette) {
	t.Helper()
	if strings.TrimSpace(fragment.Text) == "" {
		return
	}
	if fragment.Style.Foreground == "" {
		t.Errorf("%s %q has no foreground", fragment.Kind, fragment.Text)
		return
	}
	backgrounds := []string{palette.Background, palette.Surface}
	if fragment.Style.Background != "" {
		backgrounds = []string{fragment.Style.Background}
	}
	for _, background := range backgrounds {
		ratio := theme.Contrast(fragment.Style.Foreground, background)
		if ratio < themeTextContrast {
			t.Errorf("%s %q contrast = %.2f, want >= %.1f (%s on %s)",
				fragment.Kind, fragment.Text, ratio, themeTextContrast, fragment.Style.Foreground, background)
		}
	}
}

// themeTextContrast is the same 4.5:1 floor theme uses for body text. The
// render package does not import theme's unexported constant.
const themeTextContrast = 4.5
