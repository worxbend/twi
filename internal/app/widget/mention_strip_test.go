package widget

import (
	"slices"
	"testing"

	"github.com/worxbend/twi/internal/app/timeline"
	"github.com/worxbend/twi/internal/render"
	"github.com/worxbend/twi/internal/theme"
	"github.com/worxbend/twi/internal/twitch"
)

func TestMentionPrefixOnlyMatchesWordLeadingAt(t *testing.T) {
	for _, test := range []struct {
		draft  string
		prefix string
		ok     bool
	}{
		{"@ali", "ali", true},
		{"hey @ali", "ali", true},
		{"@", "", true},
		{"hey", "", false},
		{"", "", false},
		// An "@" mid-word is an address or a handle already typed out, not a
		// completion request.
		{"mail@example", "", false},
		// A completed mention followed by more text is no longer being typed.
		{"@alice said", "", false},
	} {
		prefix, ok := MentionPrefix(test.draft)
		if ok != test.ok || prefix != test.prefix {
			t.Errorf("MentionPrefix(%q) = (%q, %v), want (%q, %v)", test.draft, prefix, ok, test.prefix, test.ok)
		}
	}
}

func TestMentionStripHighlightsSelectionAndLabelsEntries(t *testing.T) {
	palette := theme.Palette{Accent: "#FF6B9D", Muted: "#8A8296"}
	matches := []*timeline.Chatter{
		{Login: "streamerguy", DisplayName: "StreamerGuy", Roles: twitch.RoleBroadcaster},
		{Login: "tanaka", DisplayName: "田中"},
	}
	glyph, _ := render.BadgeGlyph("broadcaster")
	want := []Run{
		{Text: "@", Foreground: palette.Accent, Bold: true},
		{Text: glyph + "StreamerGuy", Foreground: palette.Muted},
		{Text: " ", Foreground: palette.Muted},
		{Text: "[田中 (tanaka)]", Foreground: palette.Accent, Bold: true},
		{Text: "  tab", Foreground: palette.Muted, Italic: true},
	}
	if got := MentionStrip(matches, 1, palette); !slices.Equal(got, want) {
		t.Errorf("MentionStrip =\n%#v\nwant\n%#v", got, want)
	}
	if got := MentionStrip(nil, 0, palette); got != nil {
		t.Errorf("MentionStrip(nil) = %#v, want nil", got)
	}
}
