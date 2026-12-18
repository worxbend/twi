package widget

import (
	"slices"
	"strings"
	"testing"

	"github.com/worxbend/twi/internal/app/timeline"
	"github.com/worxbend/twi/internal/render"
	"github.com/worxbend/twi/internal/termtext"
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

func TestMentionChipsHighlightSelectionAndLabelEntries(t *testing.T) {
	tokens := theme.For(theme.DefaultPalette())
	matches := []*timeline.Chatter{
		{Login: "streamerguy", DisplayName: "StreamerGuy", Roles: twitch.RoleBroadcaster},
		{Login: "tanaka", DisplayName: "田中"},
	}
	glyph, _ := render.BadgeGlyph("broadcaster")
	want := []Run{
		{Text: "@", Foreground: tokens.AccentText, Bold: true},
		{Text: " "},
		{Text: " " + glyph + "StreamerGuy ", Foreground: tokens.Text, Background: tokens.SurfaceHi},
		{Text: " "},
		{Text: " 田中 (tanaka) ", Foreground: "#000000", Background: tokens.Accent, Bold: true},
		{Text: "  "},
		Keycap("tab", tokens),
	}
	if got := MentionChips(matches, 1, 80, tokens, "#000000"); !slices.Equal(got, want) {
		t.Errorf("MentionChips =\n%#v\nwant\n%#v", got, want)
	}
	if got := MentionChips(nil, 0, 80, tokens, "#000000"); got != nil {
		t.Errorf("MentionChips(nil) = %#v, want nil", got)
	}
}

// TestMentionChipsLeaveOutWholeChipsKeepingTheSelection narrows the row
// until chips must go: the ones that go are whole, the selected chip stays,
// and the tab keycap goes before the last chip does.
func TestMentionChipsLeaveOutWholeChipsKeepingTheSelection(t *testing.T) {
	tokens := theme.For(theme.DefaultPalette())
	var matches []*timeline.Chatter
	for _, login := range []string{"alpha", "bravo", "charlie", "delta", "echo"} {
		matches = append(matches, &timeline.Chatter{Login: login})
	}
	for room := 0; room <= 60; room++ {
		runs := MentionChips(matches, 3, room, tokens, "#000000")
		var text strings.Builder
		for _, run := range runs {
			text.WriteString(run.Text)
		}
		got := text.String()
		if !strings.Contains(got, " delta ") {
			t.Fatalf("room %d dropped the selected chip: %q", room, got)
		}
		if width := termtext.Width(got); width > room && got != "@  delta " {
			t.Fatalf("room %d drew %d cells, more than the selected chip alone: %q", room, width, got)
		}
		for _, login := range []string{"alpha", "bravo", "charlie", "echo"} {
			if strings.Contains(got, login[:3]) && !strings.Contains(got, " "+login+" ") {
				t.Fatalf("room %d cut chip %q: %q", room, login, got)
			}
		}
	}
	if got := MentionChips(matches, 3, 60, tokens, "#000000"); len(got) != 2*len(matches)+3 {
		t.Fatalf("a wide row left chips out: %#v", got)
	}
}
